package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	uploadRequestTimeout = 30 * time.Minute
	uploadChunkSize      = 256 * 1024
)

type folderRegistrar interface {
	AddFolder(ctx context.Context, name string, modifiedAt time.Time) (remoteFolder, error)
	ListFolders(ctx context.Context) ([]remoteFolder, error)
	RenameFolder(ctx context.Context, folderID, name string, expectedRevision uint64) (remoteFolder, error)
	DeleteFolder(ctx context.Context, folderID string, expectedRevision uint64) error
	ListDirectory(ctx context.Context, folderID, relativePath string) ([]remoteDirectoryEntry, error)
	UploadEntry(ctx context.Context, folderID, relativeParentPath, path string, baselines map[string]entrySyncBaseline) (*UploadResult, error)
	DownloadFile(ctx context.Context, folderID, relativePath string, destination io.Writer) (remoteDirectoryEntry, error)
}

type remoteFolder struct {
	ID         string
	Name       string
	Revision   uint64
	ModifiedAt time.Time
}

type remoteDirectoryEntry struct {
	ID          string
	Name        string
	Size        int64
	Revision    uint64
	ContentHash string
	IsDirectory bool
	ModifiedAt  time.Time
}

type syncedUploadEntry struct {
	relativePath string
	remote       remoteDirectoryEntry
}

type uploadNode struct {
	path       string
	name       string
	modifiedAt time.Time
	size       int64
	directory  bool
	children   []*uploadNode
}

type serverCredentials interface {
	ServerURL() string
	AccessToken(ctx context.Context) (string, error)
	ForceRefresh(ctx context.Context) (string, error)
}

type desktopServiceClientFactory func(baseURL string) desktopv1.DesktopServiceClient
type directoryServiceClientFactory func(baseURL string) desktopv1.DirectoryServiceClient

type serverFolderRegistrar struct {
	credentials        serverCredentials
	newClient          desktopServiceClientFactory
	newDirectoryClient directoryServiceClientFactory
}

func newAuthenticatedServerFolderRegistrar(credentials serverCredentials) *serverFolderRegistrar {
	// RPC contexts bound each request. A client-wide timeout would terminate
	// large streaming uploads after the short unary request deadline.
	httpClient := &http.Client{}
	return newServerFolderRegistrarWithClients(
		credentials,
		func(baseURL string) desktopv1.DesktopServiceClient {
			transport := connecthttp.NewTransport(httpClient, strings.TrimRight(baseURL, "/"))
			return desktopv1.NewDesktopServiceClient(connect.NewClient(transport))
		},
		func(baseURL string) desktopv1.DirectoryServiceClient {
			transport := connecthttp.NewTransport(httpClient, strings.TrimRight(baseURL, "/"))
			return desktopv1.NewDirectoryServiceClient(connect.NewClient(transport))
		},
	)
}

// newServerFolderRegistrar keeps in-process transport tests independent from HTTP.
func newServerFolderRegistrar(transport connect.Transport, accessToken func() string) *serverFolderRegistrar {
	credentials := &staticServerCredentials{accessToken: accessToken}
	return newServerFolderRegistrarWithClients(
		credentials,
		func(string) desktopv1.DesktopServiceClient {
			return desktopv1.NewDesktopServiceClient(connect.NewClient(transport))
		},
		func(string) desktopv1.DirectoryServiceClient {
			return desktopv1.NewDirectoryServiceClient(connect.NewClient(transport))
		},
	)
}

func newServerFolderRegistrarWithClient(credentials serverCredentials, newClient desktopServiceClientFactory) *serverFolderRegistrar {
	return newServerFolderRegistrarWithClients(credentials, newClient, nil)
}

func newServerFolderRegistrarWithClients(
	credentials serverCredentials,
	newClient desktopServiceClientFactory,
	newDirectoryClient directoryServiceClientFactory,
) *serverFolderRegistrar {
	return &serverFolderRegistrar{
		credentials:        credentials,
		newClient:          newClient,
		newDirectoryClient: newDirectoryClient,
	}
}

type staticServerCredentials struct {
	accessToken func() string
}

func (*staticServerCredentials) ServerURL() string { return "in-process" }

func (c *staticServerCredentials) AccessToken(context.Context) (string, error) {
	token := strings.TrimSpace(c.accessToken())
	if token == "" {
		return "", errors.New("未配置 SyncNest Server 访问令牌")
	}
	return token, nil
}

func (c *staticServerCredentials) ForceRefresh(ctx context.Context) (string, error) {
	return c.AccessToken(ctx)
}

func (r *serverFolderRegistrar) AddFolder(ctx context.Context, name string, modifiedAt time.Time) (remoteFolder, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return remoteFolder{}, err
	}

	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.AddFolderRequest{Name: name, ModifiedAt: timestamppb.New(modifiedAt)}
	response, err := callAddFolder(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return remoteFolder{}, refreshErr
		}
		response, err = callAddFolder(requestContext, client, token, request)
	}
	if err != nil {
		return remoteFolder{}, mapAddFolderError(err)
	}
	if response.GetFolder() == nil {
		return remoteFolder{}, errors.New("SyncNest Server 未返回同步文件夹")
	}
	return remoteFolderFromProto(response.GetFolder()), nil
}

func (r *serverFolderRegistrar) ListFolders(ctx context.Context) ([]remoteFolder, error) {
	client, token, err := r.authenticatedDirectoryClient(ctx)
	if err != nil {
		return nil, err
	}

	folders := make([]remoteFolder, 0)
	pageToken := ""
	for {
		requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
		request := &desktopv1.ListFoldersRequest{PageSize: 200, PageToken: pageToken}
		response, callErr := callListFolders(requestContext, client, token, request)
		if connect.CodeOf(callErr) == connect.CodeUnauthenticated {
			token, err = r.credentials.ForceRefresh(requestContext)
			if err == nil {
				response, callErr = callListFolders(requestContext, client, token, request)
			}
		}
		cancel()
		if err != nil {
			return nil, err
		}
		if callErr != nil {
			return nil, mapFolderMutationError(callErr, "读取同步文件夹失败")
		}
		for _, folder := range response.GetFolders() {
			folders = append(folders, remoteFolderFromProto(folder))
		}
		pageToken = response.GetNextPageToken()
		if pageToken == "" {
			return folders, nil
		}
	}
}

func (r *serverFolderRegistrar) RenameFolder(
	ctx context.Context,
	folderID, name string,
	expectedRevision uint64,
) (remoteFolder, error) {
	client, token, err := r.authenticatedDirectoryClient(ctx)
	if err != nil {
		return remoteFolder{}, err
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.RenameFolderRequest{
		FolderId: folderID, Name: name, ExpectedRevision: expectedRevision,
	}
	response, err := callRenameFolder(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return remoteFolder{}, refreshErr
		}
		response, err = callRenameFolder(requestContext, client, token, request)
	}
	if err != nil {
		return remoteFolder{}, mapFolderMutationError(err, "修改同步文件夹名称失败")
	}
	if response.GetFolder() == nil {
		return remoteFolder{}, errors.New("SyncNest Server 未返回同步文件夹")
	}
	return remoteFolderFromProto(response.GetFolder()), nil
}

func (r *serverFolderRegistrar) DeleteFolder(ctx context.Context, folderID string, expectedRevision uint64) error {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return err
	}

	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.DeleteFolderRequest{FolderId: folderID, ExpectedRevision: expectedRevision}
	_, err = callDeleteFolder(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return refreshErr
		}
		_, err = callDeleteFolder(requestContext, client, token, request)
	}
	if err == nil || connect.CodeOf(err) == connect.CodeNotFound {
		return nil
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errors.New("SyncNest Server 访问令牌无效或已过期")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errors.New("无法连接 SyncNest Server")
	case connect.CodeAborted:
		return errors.New("同步文件夹已在其他客户端发生变化，请刷新后重试")
	default:
		return errors.New("SyncNest Server 删除文件夹失败")
	}
}

func (r *serverFolderRegistrar) ListDirectory(ctx context.Context, folderID, relativePath string) ([]remoteDirectoryEntry, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return nil, err
	}

	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.ListDirectoryRequest{FolderId: folderID, RelativePath: relativePath}
	response, err := callListDirectory(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return nil, refreshErr
		}
		response, err = callListDirectory(requestContext, client, token, request)
	}
	if connect.CodeOf(err) == connect.CodeNotFound {
		// A local-only directory has no remote children yet. Treat it as an
		// empty remote directory so every local child is marked for upload.
		return []remoteDirectoryEntry{}, nil
	}
	if err != nil {
		return nil, mapListDirectoryError(err)
	}

	entries := make([]remoteDirectoryEntry, 0, len(response.GetEntries()))
	for _, entry := range response.GetEntries() {
		modifiedAt := time.Time{}
		if entry.GetModifiedAt() != nil && entry.GetModifiedAt().CheckValid() == nil {
			modifiedAt = entry.GetModifiedAt().AsTime()
		}
		entries = append(entries, remoteDirectoryEntry{
			ID:          entry.GetId(),
			Name:        entry.GetName(),
			Size:        int64(entry.GetSize()),
			Revision:    entry.GetRevision(),
			ContentHash: entry.GetContentHash(),
			IsDirectory: entry.GetKind() == "directory",
			ModifiedAt:  modifiedAt,
		})
	}
	return entries, nil
}

func (r *serverFolderRegistrar) DownloadFile(ctx context.Context, folderID, relativePath string, destination io.Writer) (remoteDirectoryEntry, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return remoteDirectoryEntry{}, err
	}

	requestContext, cancel := context.WithTimeout(ctx, uploadRequestTimeout)
	defer cancel()
	request := &desktopv1.DownloadFileRequest{FolderId: folderID, RelativePath: relativePath}
	entry, received, err := downloadFileWithToken(requestContext, client, token, request, destination)
	if !received && connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return remoteDirectoryEntry{}, refreshErr
		}
		entry, _, err = downloadFileWithToken(requestContext, client, token, request, destination)
	}
	if err != nil {
		return remoteDirectoryEntry{}, mapDownloadError(err)
	}
	return entry, nil
}

func downloadFileWithToken(
	ctx context.Context,
	client desktopv1.DesktopServiceClient,
	token string,
	request *desktopv1.DownloadFileRequest,
	destination io.Writer,
) (remoteDirectoryEntry, bool, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	stream, err := client.DownloadFile(requestContext, request)
	if err != nil {
		return remoteDirectoryEntry{}, false, err
	}
	first, err := stream.Receive()
	if err != nil {
		return remoteDirectoryEntry{}, false, err
	}
	metadata := first.GetMetadata()
	if metadata == nil || metadata.GetId() == "" || metadata.GetRevision() == 0 || metadata.GetKind() != "file" || metadata.GetContentHash() == "" {
		return remoteDirectoryEntry{}, true, errors.New("SyncNest Server 返回的下载文件信息无效")
	}
	modifiedAt := time.Time{}
	if metadata.GetModifiedAt() != nil && metadata.GetModifiedAt().CheckValid() == nil {
		modifiedAt = metadata.GetModifiedAt().AsTime()
	}
	entry := remoteDirectoryEntry{
		ID:          metadata.GetId(),
		Name:        metadata.GetName(),
		Size:        int64(metadata.GetSize()),
		Revision:    metadata.GetRevision(),
		ContentHash: metadata.GetContentHash(),
		ModifiedAt:  modifiedAt,
	}
	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(destination, hasher), &downloadStreamReader{stream: stream})
	if err != nil {
		return remoteDirectoryEntry{}, true, err
	}
	if written != entry.Size || hex.EncodeToString(hasher.Sum(nil)) != entry.ContentHash {
		return remoteDirectoryEntry{}, true, errors.New("下载文件大小或校验和不匹配")
	}
	return entry, true, nil
}

type downloadStreamReader struct {
	stream  desktopv1.DesktopServiceDownloadFileClientStream
	pending []byte
}

func (r *downloadStreamReader) Read(destination []byte) (int, error) {
	for len(r.pending) == 0 {
		response, err := r.stream.Receive()
		if err != nil {
			return 0, err
		}
		switch payload := response.GetPayload().(type) {
		case *desktopv1.DownloadFileResponse_Chunk:
			r.pending = payload.Chunk
		case *desktopv1.DownloadFileResponse_Metadata:
			return 0, errors.New("SyncNest Server 重复返回了下载文件信息")
		default:
			return 0, errors.New("SyncNest Server 返回了空的下载数据")
		}
	}
	read := copy(destination, r.pending)
	r.pending = r.pending[read:]
	return read, nil
}

func (r *serverFolderRegistrar) addDirectory(ctx context.Context, folderID, parentID, name string, modifiedAt time.Time) (string, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return "", err
	}

	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.AddDirectoryRequest{
		FolderId:   folderID,
		ParentId:   parentID,
		Name:       name,
		ModifiedAt: timestamppb.New(modifiedAt),
	}
	response, err := callAddDirectory(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return "", refreshErr
		}
		response, err = callAddDirectory(requestContext, client, token, request)
	}
	if err != nil {
		if connect.CodeOf(err) == connect.CodeAlreadyExists {
			return "", err
		}
		return "", mapAddFolderError(err)
	}
	if response.GetEntry() == nil {
		return "", errors.New("SyncNest Server 未返回已添加的目录")
	}
	return response.GetEntry().GetId(), nil
}

func (r *serverFolderRegistrar) findExistingDirectory(ctx context.Context, folderID, relativeParentPath, name string) (string, error) {
	entries, err := r.ListDirectory(ctx, folderID, relativeParentPath)
	if err != nil {
		return "", err
	}
	var existingID string
	for _, entry := range entries {
		if entry.Name == name {
			existingID = entry.ID
			break
		}
	}
	if existingID == "" {
		return "", errors.New("SyncNest Server 未返回已存在的文件夹")
	}

	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return "", err
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.ListDirectoryRequest{
		FolderId:     folderID,
		RelativePath: pathpkg.Join(relativeParentPath, name),
	}
	_, err = callListDirectory(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return "", refreshErr
		}
		_, err = callListDirectory(requestContext, client, token, request)
	}
	if connect.CodeOf(err) == connect.CodeNotFound {
		return "", errors.New("SyncNest Server 中同名项目不是文件夹")
	}
	if err != nil {
		return "", mapListDirectoryError(err)
	}
	return existingID, nil
}

func (r *serverFolderRegistrar) resolveDirectoryID(ctx context.Context, folderID, relativePath string) (string, error) {
	currentPath := ""
	currentID := ""
	for _, name := range strings.Split(strings.Trim(relativePath, "/"), "/") {
		if name == "" {
			continue
		}
		var err error
		currentID, err = r.findExistingDirectory(ctx, folderID, currentPath, name)
		if err != nil {
			return "", fmt.Errorf("读取远端父文件夹 %q: %w", relativePath, err)
		}
		currentPath = pathpkg.Join(currentPath, name)
	}
	return currentID, nil
}

func (r *serverFolderRegistrar) UploadEntry(ctx context.Context, folderID, relativeParentPath, path string, baselines map[string]entrySyncBaseline) (*UploadResult, error) {
	root, err := buildUploadNode(path)
	if err != nil {
		return nil, err
	}
	parentID, err := r.resolveDirectoryID(ctx, folderID, relativeParentPath)
	if err != nil {
		return nil, err
	}
	result := &UploadResult{}
	if err := r.uploadNode(ctx, folderID, parentID, relativeParentPath, root, baselines, result); err != nil {
		return nil, err
	}
	return result, nil
}

// buildUploadNode validates the complete tree before the first remote mutation.
func buildUploadNode(path string) (*uploadNode, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("读取待上传项目: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("不支持上传符号链接 %q", info.Name())
	}
	node := &uploadNode{
		path:       path,
		name:       info.Name(),
		modifiedAt: info.ModTime(),
		size:       info.Size(),
		directory:  info.IsDir(),
	}
	if info.IsDir() {
		items, err := os.ReadDir(path)
		if err != nil {
			return nil, fmt.Errorf("读取待上传文件夹 %q: %w", info.Name(), err)
		}
		node.children = make([]*uploadNode, 0, len(items))
		for _, item := range items {
			child, err := buildUploadNode(filepath.Join(path, item.Name()))
			if err != nil {
				return nil, err
			}
			node.children = append(node.children, child)
		}
		return node, nil
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("不支持上传特殊文件 %q", info.Name())
	}
	return node, nil
}

func (r *serverFolderRegistrar) uploadNode(
	ctx context.Context,
	folderID string,
	parentID string,
	relativeParentPath string,
	node *uploadNode,
	baselines map[string]entrySyncBaseline,
	result *UploadResult,
) error {
	if node.directory {
		directoryID, err := r.addDirectory(ctx, folderID, parentID, node.name, node.modifiedAt)
		existing := false
		if connect.CodeOf(err) == connect.CodeAlreadyExists {
			directoryID, err = r.findExistingDirectory(ctx, folderID, relativeParentPath, node.name)
			existing = err == nil
		}
		if err != nil {
			return fmt.Errorf("上传文件夹 %q: %w", node.name, err)
		}
		result.Folders++
		if existing {
			result.Existing++
		}
		childParentPath := pathpkg.Join(relativeParentPath, node.name)
		for _, child := range node.children {
			if err := r.uploadNode(ctx, folderID, directoryID, childParentPath, child, baselines, result); err != nil {
				return err
			}
		}
		return nil
	}
	relativePath := pathpkg.Join(relativeParentPath, node.name)
	remoteEntry, err := r.uploadFile(ctx, folderID, parentID, node, baselines[relativePath])
	if err != nil {
		return fmt.Errorf("上传文件 %q: %w", node.name, err)
	}
	result.Files++
	result.Bytes += node.size
	result.synced = append(result.synced, syncedUploadEntry{relativePath: relativePath, remote: remoteEntry})
	return nil
}

func (r *serverFolderRegistrar) uploadFile(
	ctx context.Context,
	folderID string,
	parentID string,
	node *uploadNode,
	baseline entrySyncBaseline,
) (remoteDirectoryEntry, error) {
	contentHash, mediaType, err := inspectUploadFile(node)
	if err != nil {
		return remoteDirectoryEntry{}, err
	}
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return remoteDirectoryEntry{}, err
	}

	requestContext, cancel := context.WithTimeout(ctx, uploadRequestTimeout)
	defer cancel()
	requestContext, callInfo := connect.NewClientContext(requestContext)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	stream, err := client.UploadFile(requestContext)
	if err != nil {
		return remoteDirectoryEntry{}, mapUploadError(err)
	}
	if err := stream.Send(&desktopv1.UploadFileRequest{
		Payload: &desktopv1.UploadFileRequest_Metadata{Metadata: &desktopv1.UploadFileMetadata{
			FolderId:            folderID,
			ParentId:            parentID,
			Name:                node.name,
			Size:                uint64(node.size),
			ContentHash:         contentHash,
			MediaType:           mediaType,
			ModifiedAt:          timestamppb.New(node.modifiedAt),
			ExpectedEntryId:     baseline.remoteEntryID,
			ExpectedRevision:    baseline.remoteRevision,
			ExpectedContentHash: baseline.contentHash,
		}},
	}); err != nil {
		return receiveUploadResponse(stream, contentHash)
	}

	file, err := os.Open(node.path)
	if err != nil {
		return remoteDirectoryEntry{}, fmt.Errorf("打开文件: %w", err)
	}
	defer file.Close()
	buffer := make([]byte, uploadChunkSize)
	for {
		read, readErr := file.Read(buffer)
		if read > 0 {
			chunk := append([]byte(nil), buffer[:read]...)
			if err := stream.Send(&desktopv1.UploadFileRequest{
				Payload: &desktopv1.UploadFileRequest_Chunk{Chunk: chunk},
			}); err != nil {
				return receiveUploadResponse(stream, contentHash)
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return remoteDirectoryEntry{}, fmt.Errorf("读取文件: %w", readErr)
		}
	}
	return receiveUploadResponse(stream, contentHash)
}

func receiveUploadResponse(stream desktopv1.DesktopServiceUploadFileClientStream, expectedHash string) (remoteDirectoryEntry, error) {
	response, err := stream.CloseAndReceive()
	if err != nil {
		return remoteDirectoryEntry{}, mapUploadError(err)
	}
	if response.GetEntry() == nil {
		return remoteDirectoryEntry{}, errors.New("SyncNest Server 未返回已上传的文件")
	}
	entry := response.GetEntry()
	if entry.GetId() == "" || entry.GetRevision() == 0 || entry.GetKind() != "file" || entry.GetContentHash() != expectedHash {
		return remoteDirectoryEntry{}, errors.New("SyncNest Server 返回的文件版本或校验和无效")
	}
	modifiedAt := time.Time{}
	if entry.GetModifiedAt() != nil && entry.GetModifiedAt().CheckValid() == nil {
		modifiedAt = entry.GetModifiedAt().AsTime()
	}
	return remoteDirectoryEntry{
		ID:          entry.GetId(),
		Name:        entry.GetName(),
		Size:        int64(entry.GetSize()),
		Revision:    entry.GetRevision(),
		ContentHash: entry.GetContentHash(),
		IsDirectory: entry.GetKind() == "directory",
		ModifiedAt:  modifiedAt,
	}, nil
}

func (r *serverFolderRegistrar) authenticatedClient(ctx context.Context) (desktopv1.DesktopServiceClient, string, error) {
	serverURL := r.credentials.ServerURL()
	if serverURL == "" {
		return nil, "", errNotAuthenticated
	}
	token, err := r.credentials.AccessToken(ctx)
	if err != nil {
		return nil, "", err
	}
	return r.newClient(serverURL), token, nil
}

func (r *serverFolderRegistrar) authenticatedDirectoryClient(ctx context.Context) (desktopv1.DirectoryServiceClient, string, error) {
	serverURL := r.credentials.ServerURL()
	if serverURL == "" || r.newDirectoryClient == nil {
		return nil, "", errNotAuthenticated
	}
	token, err := r.credentials.AccessToken(ctx)
	if err != nil {
		return nil, "", err
	}
	return r.newDirectoryClient(serverURL), token, nil
}

func remoteFolderFromProto(folder *desktopv1.Folder) remoteFolder {
	modifiedAt := time.Time{}
	if folder.GetModifiedAt() != nil && folder.GetModifiedAt().CheckValid() == nil {
		modifiedAt = folder.GetModifiedAt().AsTime()
	}
	return remoteFolder{
		ID:         folder.GetId(),
		Name:       folder.GetName(),
		Revision:   folder.GetRevision(),
		ModifiedAt: modifiedAt,
	}
}

func callAddFolder(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.AddFolderRequest) (*desktopv1.AddFolderResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.AddFolder(requestContext, request)
}

func callAddDirectory(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.AddDirectoryRequest) (*desktopv1.AddDirectoryResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.AddDirectory(requestContext, request)
}

func callListDirectory(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.ListDirectoryRequest) (*desktopv1.ListDirectoryResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.ListDirectory(requestContext, request)
}

func callListFolders(ctx context.Context, client desktopv1.DirectoryServiceClient, token string, request *desktopv1.ListFoldersRequest) (*desktopv1.ListFoldersResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.ListFolders(requestContext, request)
}

func callRenameFolder(ctx context.Context, client desktopv1.DirectoryServiceClient, token string, request *desktopv1.RenameFolderRequest) (*desktopv1.RenameFolderResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.RenameFolder(requestContext, request)
}

func mapListDirectoryError(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errors.New("SyncNest Server 访问令牌无效或已过期")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errors.New("无法连接 SyncNest Server")
	default:
		return errors.New("SyncNest Server 读取目录失败")
	}
}

func mapDownloadError(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errors.New("SyncNest Server 访问令牌无效或已过期")
	case connect.CodeNotFound:
		return errors.New("服务器上的文件已不存在")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errors.New("无法连接 SyncNest Server")
	default:
		return fmt.Errorf("下载文件失败: %w", err)
	}
}

func mapAddFolderError(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeAlreadyExists:
		return errors.New("SyncNest Server 中已存在同名文件夹")
	case connect.CodeUnauthenticated:
		return errors.New("SyncNest Server 访问令牌无效或已过期")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errors.New("无法连接 SyncNest Server")
	default:
		return errors.New("SyncNest Server 添加文件夹失败")
	}
}

func mapFolderMutationError(err error, fallback string) error {
	switch connect.CodeOf(err) {
	case connect.CodeAlreadyExists:
		return errors.New("SyncNest Server 中已存在同名文件夹")
	case connect.CodeAborted:
		return errors.New("同步文件夹已在其他客户端发生变化，请刷新后重试")
	case connect.CodeNotFound:
		return errors.New("同步文件夹已被删除")
	case connect.CodeUnauthenticated:
		return errors.New("SyncNest Server 访问令牌无效或已过期")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errors.New("无法连接 SyncNest Server")
	default:
		return errors.New(fallback)
	}
}

func callDeleteFolder(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.DeleteFolderRequest) (*desktopv1.DeleteFolderResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.DeleteFolder(requestContext, request)
}

func inspectUploadFile(node *uploadNode) (string, string, error) {
	file, err := os.Open(node.path)
	if err != nil {
		return "", "", fmt.Errorf("打开文件: %w", err)
	}
	defer file.Close()

	hasher := sha256.New()
	header := make([]byte, 512)
	headerSize := 0
	buffer := make([]byte, uploadChunkSize)
	var total int64
	for {
		read, readErr := file.Read(buffer)
		if read > 0 {
			if headerSize < len(header) {
				headerSize += copy(header[headerSize:], buffer[:read])
			}
			if _, err := hasher.Write(buffer[:read]); err != nil {
				return "", "", fmt.Errorf("计算文件校验和: %w", err)
			}
			total += int64(read)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", "", fmt.Errorf("读取文件: %w", readErr)
		}
	}
	if total != node.size {
		return "", "", errors.New("文件在上传准备期间发生变化，请重试")
	}

	mediaType := mime.TypeByExtension(strings.ToLower(filepath.Ext(node.name)))
	if mediaType == "" {
		mediaType = http.DetectContentType(header[:headerSize])
	}
	return hex.EncodeToString(hasher.Sum(nil)), mediaType, nil
}

func mapUploadError(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeAlreadyExists:
		return errors.New("SyncNest Server 中已存在同名项目")
	case connect.CodeUnauthenticated:
		return errors.New("SyncNest Server 访问令牌无效或已过期")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errors.New("无法连接 SyncNest Server")
	case connect.CodeInvalidArgument:
		return errors.New("SyncNest Server 拒绝了文件内容或元数据")
	case connect.CodeAborted:
		return errors.New("服务器文件已被其他客户端修改，请刷新后处理冲突")
	default:
		return errors.New("SyncNest Server 上传文件失败")
	}
}
