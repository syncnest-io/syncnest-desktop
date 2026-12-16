package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/syncnest-io/syncnest-desktop/internal/drive"
	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	serverRequestTimeout   = 15 * time.Second
	uploadReadBufferSize   = 256 * 1024
	progressReportInterval = 100 * time.Millisecond
)

var errNotAuthenticated = errors.New("尚未登录 SyncNest Server")

type serverCredentials = drive.Credentials

type transferProgress func(relativePath string, transferred, total int64, bytesPerSecond float64)

type uploadNode struct {
	Path       string
	name       string
	modifiedAt time.Time
	size       int64
	directory  bool
	children   []*uploadNode
}

type desktopServiceClientFactory func(baseURL string) desktopv1.DesktopServiceClient
type directoryServiceClientFactory func(baseURL string) desktopv1.DirectoryServiceClient

type serverFolderRegistrar struct {
	credentials        serverCredentials
	newClient          desktopServiceClientFactory
	newDirectoryClient directoryServiceClientFactory
	httpClient         *http.Client
}

func newAuthenticatedServerFolderRegistrar(credentials serverCredentials) *serverFolderRegistrar {
	// Unary calls carry their own short request deadlines. The file data plane
	// uses a separate client without an overall timeout so that a large
	// transfer is stopped only by cancellation or an idle connection.
	httpClient := &http.Client{}
	registrar := newServerFolderRegistrarWithClients(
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
	registrar.httpClient = newFileTransferHTTPClient()
	return registrar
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
		httpClient:         http.DefaultClient,
	}
}

type staticServerCredentials struct {
	accessToken func() string
}

func (*staticServerCredentials) ServerURL() string { return "http://in-process" }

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

func (r *serverFolderRegistrar) DeleteEntry(ctx context.Context, folderID, entryID string, expectedRevision uint64) error {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return err
	}

	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.DeleteEntryRequest{
		FolderId: folderID, EntryId: entryID, ExpectedRevision: expectedRevision,
	}
	_, err = callDeleteEntry(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return refreshErr
		}
		_, err = callDeleteEntry(requestContext, client, token, request)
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
		return errors.New("服务器项目已被其他客户端修改，请刷新后处理冲突")
	default:
		return errors.New("SyncNest Server 删除项目失败")
	}
}

func (r *serverFolderRegistrar) LatestEntryChangeCursor(ctx context.Context, folderID string) (uint64, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return 0, err
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.GetEntryChangeCursorRequest{FolderId: folderID}
	response, err := callGetEntryChangeCursor(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return 0, refreshErr
		}
		response, err = callGetEntryChangeCursor(requestContext, client, token, request)
	}
	if err != nil {
		return 0, mapListDirectoryError(err)
	}
	return response.GetSequence(), nil
}

func (r *serverFolderRegistrar) MoveEntry(
	ctx context.Context,
	folderID, entryID string,
	expectedRevision uint64,
	parentID, name string,
) (remoteDirectoryEntry, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return remoteDirectoryEntry{}, err
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.MoveEntryRequest{
		FolderId: folderID, EntryId: entryID, ExpectedRevision: expectedRevision,
		ParentId: parentID, Name: name,
	}
	response, err := callMoveEntry(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return remoteDirectoryEntry{}, refreshErr
		}
		response, err = callMoveEntry(requestContext, client, token, request)
	}
	switch connect.CodeOf(err) {
	case connect.CodeAlreadyExists:
		return remoteDirectoryEntry{}, errors.New("服务器目标位置已存在同名项目")
	case connect.CodeNotFound:
		return remoteDirectoryEntry{}, errors.New("服务器项目已被删除")
	case connect.CodeAborted:
		return remoteDirectoryEntry{}, errors.New("服务器项目已被其他客户端修改，请刷新后处理冲突")
	case connect.CodeUnauthenticated:
		return remoteDirectoryEntry{}, errors.New("SyncNest Server 访问令牌无效或已过期")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return remoteDirectoryEntry{}, errors.New("无法连接 SyncNest Server")
	case connect.CodeInvalidArgument:
		return remoteDirectoryEntry{}, errors.New("服务器拒绝了移动请求")
	default:
		if err != nil {
			return remoteDirectoryEntry{}, errors.New("SyncNest Server 移动项目失败")
		}
	}
	if response.GetEntry() == nil {
		return remoteDirectoryEntry{}, errors.New("SyncNest Server 未返回移动后的项目")
	}
	return remoteEntryFromProto(response.GetEntry()), nil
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

func (r *serverFolderRegistrar) ListEntryChanges(ctx context.Context, folderID string, afterSequence uint64) (remoteEntryChangesPage, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return remoteEntryChangesPage{}, err
	}

	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.ListEntryChangesRequest{
		FolderId: folderID, AfterSequence: afterSequence, PageSize: 200,
	}
	response, err := callListEntryChanges(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(requestContext)
		if refreshErr != nil {
			return remoteEntryChangesPage{}, refreshErr
		}
		response, err = callListEntryChanges(requestContext, client, token, request)
	}
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		return remoteEntryChangesPage{NextSequence: afterSequence}, nil
	}
	if err != nil {
		return remoteEntryChangesPage{}, mapListDirectoryError(err)
	}
	if response.GetNextSequence() < afterSequence {
		return remoteEntryChangesPage{}, errors.New("SyncNest Server 返回了无效的变更游标")
	}

	page := remoteEntryChangesPage{
		Changes:      make([]remoteEntryChange, 0, len(response.GetChanges())),
		NextSequence: response.GetNextSequence(), HasMore: response.GetHasMore(),
	}
	previousSequence := afterSequence
	for _, change := range response.GetChanges() {
		if change.GetSequence() <= previousSequence || change.GetSequence() > page.NextSequence ||
			change.GetEntryId() == "" || change.GetRevision() == 0 {
			return remoteEntryChangesPage{}, errors.New("SyncNest Server 返回了无效的条目变更")
		}
		changedAt := time.Time{}
		if change.GetChangedAt() != nil {
			if err := change.GetChangedAt().CheckValid(); err != nil {
				return remoteEntryChangesPage{}, errors.New("SyncNest Server 返回了无效的变更时间")
			}
			changedAt = change.GetChangedAt().AsTime()
		}
		page.Changes = append(page.Changes, remoteEntryChange{
			Sequence: change.GetSequence(), EntryID: change.GetEntryId(),
			RelativePath: change.GetRelativePath(), PreviousRelativePath: change.GetPreviousRelativePath(),
			Kind: change.GetKind(), EntryKind: change.GetEntryKind(),
			Revision: change.GetRevision(), ChangedAt: changedAt,
		})
		previousSequence = change.GetSequence()
	}
	if page.HasMore && len(page.Changes) == 0 {
		return remoteEntryChangesPage{}, errors.New("SyncNest Server 返回了无效的变更分页")
	}
	return page, nil
}

func (r *serverFolderRegistrar) DownloadFile(ctx context.Context, folderID, relativePath string, destination io.Writer, offset int64, progress transferProgress, limiter *bandwidthLimiter) (remoteDirectoryEntry, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return remoteDirectoryEntry{}, err
	}

	prepareContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	request := &desktopv1.PrepareDownloadRequest{FolderId: folderID, RelativePath: relativePath}
	response, err := callPrepareDownload(prepareContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(prepareContext)
		if refreshErr != nil {
			return remoteDirectoryEntry{}, refreshErr
		}
		response, err = callPrepareDownload(prepareContext, client, token, request)
	}
	if err != nil {
		return remoteDirectoryEntry{}, mapDownloadError(err)
	}
	metadata := response.GetEntry()
	if metadata == nil || metadata.GetId() == "" || metadata.GetRevision() == 0 || metadata.GetKind() != "file" || metadata.GetContentHash() == "" {
		return remoteDirectoryEntry{}, errors.New("SyncNest Server 返回的下载文件信息无效")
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
	if offset < 0 || offset > entry.Size {
		return remoteDirectoryEntry{}, errDownloadRestart
	}
	if offset == entry.Size {
		// Everything is already present in the staging file; the caller still
		// validates the full checksum before publishing it.
		return entry, nil
	}
	if response.GetDownloadUrl() == "" {
		return remoteDirectoryEntry{}, errors.New("SyncNest Server 未返回下载地址")
	}
	written, status, err := r.downloadHTTP(ctx, response.GetDownloadUrl(), token, destination, offset, relativePath, entry.Size, progress, limiter)
	if status == http.StatusUnauthorized {
		token, refreshErr := r.credentials.ForceRefresh(ctx)
		if refreshErr != nil {
			return remoteDirectoryEntry{}, refreshErr
		}
		written, status, err = r.downloadHTTP(ctx, response.GetDownloadUrl(), token, destination, offset, relativePath, entry.Size, progress, limiter)
	}
	if err != nil {
		return remoteDirectoryEntry{}, mapFileHTTPError("下载文件", status, err)
	}
	if offset+written != entry.Size {
		return remoteDirectoryEntry{}, errors.New("下载文件大小不匹配")
	}
	return entry, nil
}

func (r *serverFolderRegistrar) PutBlobVariant(ctx context.Context, entryID string, entryRevision uint64, variant blobVariant) error {
	if entryID == "" || entryRevision == 0 || variant.Name == "" || len(variant.Content) == 0 {
		return errors.New("缩略图参数无效")
	}
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(variant.Content)
	request := &desktopv1.PutBlobVariantRequest{
		EntryId: entryID, EntryRevision: entryRevision, Variant: variant.Name,
		Content: variant.Content, ContentHash: hex.EncodeToString(digest[:]), MediaType: variant.MediaType,
		Width: variant.Width, Height: variant.Height,
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	response, err := callPutBlobVariant(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, err = r.credentials.ForceRefresh(requestContext)
		if err == nil {
			response, err = callPutBlobVariant(requestContext, client, token, request)
		}
	}
	if err != nil {
		return mapBlobVariantError(err, "上传缩略图失败")
	}
	if response.GetVariant() != variant.Name || response.GetMediaType() != variant.MediaType ||
		response.GetWidth() != variant.Width || response.GetHeight() != variant.Height {
		return errors.New("SyncNest Server 返回了无效的缩略图信息")
	}
	return nil
}

func (r *serverFolderRegistrar) GetBlobVariant(ctx context.Context, folderID, relativePath, variantName string) (blobVariant, error) {
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return blobVariant{}, err
	}
	request := &desktopv1.GetBlobVariantRequest{
		FolderId: folderID, RelativePath: relativePath, Variant: variantName,
	}
	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	response, err := callGetBlobVariant(requestContext, client, token, request)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, err = r.credentials.ForceRefresh(requestContext)
		if err == nil {
			response, err = callGetBlobVariant(requestContext, client, token, request)
		}
	}
	if err != nil {
		return blobVariant{}, mapBlobVariantError(err, "读取缩略图失败")
	}
	if response.GetVariant() != variantName || len(response.GetContent()) == 0 || response.GetMediaType() == "" ||
		response.GetWidth() == 0 || response.GetHeight() == 0 {
		return blobVariant{}, errors.New("SyncNest Server 返回了无效的缩略图")
	}
	return blobVariant{
		Name: response.GetVariant(), Content: response.GetContent(), MediaType: response.GetMediaType(),
		Width: response.GetWidth(), Height: response.GetHeight(),
	}, nil
}

var errDownloadRestart = errors.New("download must restart from the beginning")

func (r *serverFolderRegistrar) downloadHTTP(ctx context.Context, rawURL, token string, destination io.Writer, offset int64, relativePath string, total int64, progress transferProgress, limiter *bandwidthLimiter) (int64, int, error) {
	fileURL, err := r.resolveFileURL(rawURL)
	if err != nil {
		return 0, 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return 0, 0, fmt.Errorf("创建下载请求: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if offset > 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	response, err := r.httpClient.Do(request)
	if err != nil {
		return 0, 0, fmt.Errorf("下载文件: %w", err)
	}
	defer response.Body.Close()
	switch {
	case offset == 0 && response.StatusCode == http.StatusOK:
	case offset > 0 && response.StatusCode == http.StatusPartialContent:
		if start, rangeErr := parseContentRangeStart(response.Header.Get("Content-Range")); rangeErr != nil || start != offset {
			_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 8<<10))
			return 0, response.StatusCode, errDownloadRestart
		}
	case offset > 0 && response.StatusCode == http.StatusOK:
		// The server ignored the range request and is sending the whole file.
		// Restart from scratch instead of appending a duplicate prefix.
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 8<<10))
		return 0, response.StatusCode, errDownloadRestart
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 8<<10))
		return 0, response.StatusCode, fmt.Errorf("下载文件: SyncNest Server 返回 HTTP %d", response.StatusCode)
	}
	reporter := newProgressReporterAt(relativePath, total, offset, progress)
	defer reporter.stop()
	written, err := io.Copy(reporter.writer(ctx, destination, limiter), response.Body)
	if err != nil {
		return written, response.StatusCode, fmt.Errorf("接收下载内容: %w", err)
	}
	reporter.complete()
	return written, response.StatusCode, nil
}

// parseContentRangeStart extracts the first byte of a 206 response range such
// as "bytes 1048576-2097151/2097152".
func parseContentRangeStart(header string) (int64, error) {
	spec, ok := strings.CutPrefix(strings.TrimSpace(header), "bytes ")
	if !ok {
		return 0, errors.New("invalid content range")
	}
	rangePart, _, ok := strings.Cut(spec, "/")
	if !ok {
		return 0, errors.New("invalid content range")
	}
	start, _, ok := strings.Cut(rangePart, "-")
	if !ok {
		return 0, errors.New("invalid content range")
	}
	return strconv.ParseInt(start, 10, 64)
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

// findMatchingRemoteFile returns the file at relativeParentPath/name when the
// server copy already has the same content hash and size as the local file.
func (r *serverFolderRegistrar) findMatchingRemoteFile(ctx context.Context, folderID, relativeParentPath, name, contentHash string, size int64) (remoteDirectoryEntry, bool, error) {
	entries, err := r.ListDirectory(ctx, folderID, relativeParentPath)
	if err != nil {
		return remoteDirectoryEntry{}, false, err
	}
	for _, entry := range entries {
		if entry.Name != name || entry.IsDirectory {
			continue
		}
		if entry.ContentHash == contentHash && entry.Size == size {
			return entry, true, nil
		}
		return remoteDirectoryEntry{}, false, nil
	}
	return remoteDirectoryEntry{}, false, nil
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

func (r *serverFolderRegistrar) UploadEntry(ctx context.Context, folderID, relativeParentPath, path string, includeHidden bool, baselines map[string]entrySyncBaseline, progress transferProgress, limiter *bandwidthLimiter) (*UploadResult, error) {
	root, err := buildUploadNode(path, includeHidden)
	if err != nil {
		return nil, err
	}
	parentID, err := r.resolveDirectoryID(ctx, folderID, relativeParentPath)
	if err != nil {
		return nil, err
	}
	result := &UploadResult{}
	if err := r.uploadNode(ctx, folderID, parentID, relativeParentPath, root, baselines, result, progress, limiter); err != nil {
		return nil, err
	}
	return result, nil
}

// buildUploadNode validates the complete tree before the first remote mutation.
func buildUploadNode(path string, includeHidden bool) (*uploadNode, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("读取待上传项目: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("不支持上传符号链接 %q", info.Name())
	}
	node := &uploadNode{
		Path:       path,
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
			if isSyncNestInternalName(item.Name()) {
				continue
			}
			if !includeHidden && isHiddenName(item.Name()) {
				continue
			}
			child, err := buildUploadNode(filepath.Join(path, item.Name()), includeHidden)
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

func isHiddenName(name string) bool {
	return strings.HasPrefix(name, ".") && name != "." && name != ".."
}

func (r *serverFolderRegistrar) uploadNode(
	ctx context.Context,
	folderID string,
	parentID string,
	relativeParentPath string,
	node *uploadNode,
	baselines map[string]entrySyncBaseline,
	result *UploadResult,
	progress transferProgress,
	limiter *bandwidthLimiter,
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
			if err := r.uploadNode(ctx, folderID, directoryID, childParentPath, child, baselines, result, progress, limiter); err != nil {
				return err
			}
		}
		return nil
	}
	relativePath := pathpkg.Join(relativeParentPath, node.name)
	remoteEntry, err := r.uploadFile(ctx, folderID, parentID, node, baselines[relativePath], relativePath, progress, limiter)
	if err != nil {
		return fmt.Errorf("上传文件 %q: %w", node.name, err)
	}
	result.Files++
	result.Bytes += node.size
	result.Synced = append(result.Synced, syncedUploadEntry{RelativePath: relativePath, Remote: remoteEntry})
	return nil
}

func (r *serverFolderRegistrar) uploadFile(
	ctx context.Context,
	folderID string,
	parentID string,
	node *uploadNode,
	baseline entrySyncBaseline,
	relativePath string,
	progress transferProgress,
	limiter *bandwidthLimiter,
) (remoteDirectoryEntry, error) {
	contentHash, mediaType, err := inspectUploadFile(node)
	if err != nil {
		return remoteDirectoryEntry{}, err
	}
	client, token, err := r.authenticatedClient(ctx)
	if err != nil {
		return remoteDirectoryEntry{}, err
	}

	prepareContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	prepareRequest := &desktopv1.PrepareUploadRequest{
		FolderId:            folderID,
		ParentId:            parentID,
		Name:                node.name,
		Size:                uint64(node.size),
		ContentHash:         contentHash,
		MediaType:           mediaType,
		ModifiedAt:          timestamppb.New(node.modifiedAt),
		ExpectedEntryId:     baseline.RemoteEntryID,
		ExpectedRevision:    baseline.RemoteRevision,
		ExpectedContentHash: baseline.ContentHash,
	}
	prepared, err := callPrepareUpload(prepareContext, client, token, prepareRequest)
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, err = r.credentials.ForceRefresh(prepareContext)
		if err == nil {
			prepared, err = callPrepareUpload(prepareContext, client, token, prepareRequest)
		}
	}
	if connect.CodeOf(err) == connect.CodeAlreadyExists {
		// A resumed directory transfer may have already uploaded this file
		// before the pause, but its sync baseline was not persisted yet. When
		// the server copy already matches the local content we can continue
		// instead of failing the whole operation.
		parentPath := pathpkg.Dir(relativePath)
		if parentPath == "." {
			parentPath = ""
		}
		if existing, ok, findErr := r.findMatchingRemoteFile(ctx, folderID, parentPath, node.name, contentHash, node.size); findErr == nil && ok {
			return existing, nil
		}
	}
	if err != nil {
		return remoteDirectoryEntry{}, mapUploadError(err)
	}
	if prepared.GetUploadId() == "" || (!prepared.GetUploadSkipped() && prepared.GetUploadUrl() == "") {
		return remoteDirectoryEntry{}, errors.New("SyncNest Server 未返回有效的上传会话")
	}

	offset := int64(prepared.GetReceivedSize())
	if offset < 0 || offset > node.size {
		// A stored offset that cannot belong to this file means the resumable
		// buffer is unusable; fall back to sending the complete file again.
		offset = 0
	}
	if !prepared.GetUploadSkipped() {
		status, err := r.uploadHTTP(ctx, prepared.GetUploadUrl(), token, node.Path, node.size, offset, mediaType, relativePath, progress, limiter)
		if status == http.StatusUnauthorized {
			token, refreshErr := r.credentials.ForceRefresh(ctx)
			if refreshErr != nil {
				return remoteDirectoryEntry{}, refreshErr
			}
			status, err = r.uploadHTTP(ctx, prepared.GetUploadUrl(), token, node.Path, node.size, offset, mediaType, relativePath, progress, limiter)
		}
		if err != nil {
			// Keep the resumable session for pauses, network failures, and server
			// errors so a later attempt can continue from the stored offset. Only
			// drop it when the server rejected the request irrecoverably.
			if shouldAbortUpload(status, err) {
				abortContext, cancelAbort := context.WithTimeout(ctx, serverRequestTimeout)
				_ = callAbortUpload(abortContext, client, token, &desktopv1.AbortUploadRequest{UploadId: prepared.GetUploadId()})
				cancelAbort()
			}
			return remoteDirectoryEntry{}, mapFileHTTPError("上传文件", status, err)
		}
	}

	// The streamed body may legitimately run for hours, so completion needs its
	// own short deadline instead of reusing the prepare context.
	completeContext, cancelComplete := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancelComplete()
	completed, err := callCompleteUpload(completeContext, client, token, &desktopv1.CompleteUploadRequest{UploadId: prepared.GetUploadId()})
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		token, refreshErr := r.credentials.ForceRefresh(completeContext)
		if refreshErr != nil {
			return remoteDirectoryEntry{}, refreshErr
		}
		completed, err = callCompleteUpload(completeContext, client, token, &desktopv1.CompleteUploadRequest{UploadId: prepared.GetUploadId()})
	}
	if err != nil {
		return remoteDirectoryEntry{}, mapUploadError(err)
	}
	entry := completed.GetEntry()
	if entry == nil || entry.GetId() == "" || entry.GetRevision() == 0 || entry.GetKind() != "file" || entry.GetContentHash() != contentHash {
		return remoteDirectoryEntry{}, errors.New("SyncNest Server 返回的文件版本或校验和无效")
	}
	return remoteEntryFromProto(entry), nil
}

func (r *serverFolderRegistrar) uploadHTTP(ctx context.Context, rawURL, token, filePath string, size, offset int64, mediaType, relativePath string, progress transferProgress, limiter *bandwidthLimiter) (int, error) {
	fileURL, err := r.resolveFileURL(rawURL)
	if err != nil {
		return 0, err
	}
	file, err := os.Open(filePath)
	if err != nil {
		return 0, fmt.Errorf("打开文件: %w", err)
	}
	defer file.Close()
	if offset > 0 {
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return 0, fmt.Errorf("定位上传断点: %w", err)
		}
	}
	reporter := newProgressReporterAt(relativePath, size, offset, progress)
	defer reporter.stop()
	var body io.Reader = http.NoBody
	if size > offset {
		body = reporter.reader(ctx, file, limiter)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, fileURL, body)
	if err != nil {
		return 0, fmt.Errorf("创建上传请求: %w", err)
	}
	request.ContentLength = size - offset
	request.Header.Set("Authorization", "Bearer "+token)
	if mediaType != "" {
		request.Header.Set("Content-Type", mediaType)
	}
	if offset > 0 {
		end := size - 1
		if end < offset {
			// An offset equal to the file size means the buffer already holds
			// every byte; the zero-length request only asks the server to commit.
			end = offset
		}
		request.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, end, size))
	}
	response, err := r.httpClient.Do(request)
	if err != nil {
		return 0, fmt.Errorf("上传文件: %w", err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 8<<10))
	if response.StatusCode != http.StatusNoContent {
		return response.StatusCode, fmt.Errorf("SyncNest Server 返回 HTTP %d", response.StatusCode)
	}
	reporter.complete()
	return response.StatusCode, nil
}

// shouldAbortUpload reports whether an upload failure means the server session
// can never be resumed, so keeping it around would only waste the open session.
func shouldAbortUpload(status int, err error) bool {
	if err == nil {
		return false
	}
	switch status {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusGone,
		http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return true
	default:
		return false
	}
}
func (r *serverFolderRegistrar) resolveFileURL(rawURL string) (string, error) {
	base, err := url.Parse(strings.TrimRight(r.credentials.ServerURL(), "/") + "/")
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", errors.New("SyncNest Server 地址无效")
	}
	reference, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("解析文件地址: %w", err)
	}
	resolved := base.ResolveReference(reference)
	if resolved.Scheme != base.Scheme || resolved.Host != base.Host {
		return "", errors.New("SyncNest Server 返回了跨站文件地址")
	}
	return resolved.String(), nil
}

func remoteEntryFromProto(entry *desktopv1.DriveEntry) remoteDirectoryEntry {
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
	}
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

func callListEntryChanges(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.ListEntryChangesRequest) (*desktopv1.ListEntryChangesResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.ListEntryChanges(requestContext, request)
}

func callGetEntryChangeCursor(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.GetEntryChangeCursorRequest) (*desktopv1.GetEntryChangeCursorResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.GetEntryChangeCursor(requestContext, request)
}

func callMoveEntry(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.MoveEntryRequest) (*desktopv1.MoveEntryResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.MoveEntry(requestContext, request)
}

func callPrepareUpload(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.PrepareUploadRequest) (*desktopv1.PrepareUploadResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.PrepareUpload(requestContext, request)
}

func callCompleteUpload(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.CompleteUploadRequest) (*desktopv1.CompleteUploadResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.CompleteUpload(requestContext, request)
}

func callAbortUpload(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.AbortUploadRequest) error {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	_, err := client.AbortUpload(requestContext, request)
	return err
}

func callPrepareDownload(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.PrepareDownloadRequest) (*desktopv1.PrepareDownloadResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.PrepareDownload(requestContext, request)
}

func callPutBlobVariant(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.PutBlobVariantRequest) (*desktopv1.PutBlobVariantResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.PutBlobVariant(requestContext, request)
}

func callGetBlobVariant(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.GetBlobVariantRequest) (*desktopv1.GetBlobVariantResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.GetBlobVariant(requestContext, request)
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

func mapBlobVariantError(err error, fallback string) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnauthenticated:
		return errors.New("SyncNest Server 访问令牌无效或已过期")
	case connect.CodeNotFound:
		return errRemoteBlobVariantNotFound
	case connect.CodeInvalidArgument:
		return errors.New("服务器拒绝了缩略图")
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded:
		return errors.New("无法连接 SyncNest Server")
	default:
		return errors.New(fallback)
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

func callDeleteEntry(ctx context.Context, client desktopv1.DesktopServiceClient, token string, request *desktopv1.DeleteEntryRequest) (*desktopv1.DeleteEntryResponse, error) {
	requestContext, callInfo := connect.NewClientContext(ctx)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)
	return client.DeleteEntry(requestContext, request)
}

func inspectUploadFile(node *uploadNode) (string, string, error) {
	file, err := os.Open(node.Path)
	if err != nil {
		return "", "", fmt.Errorf("打开文件: %w", err)
	}
	defer file.Close()

	hasher := sha256.New()
	header := make([]byte, 512)
	headerSize := 0
	buffer := make([]byte, uploadReadBufferSize)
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

func mapFileHTTPError(operation string, status int, err error) error {
	switch status {
	case http.StatusUnauthorized:
		return errors.New("SyncNest Server 访问令牌无效或已过期")
	case http.StatusNotFound, http.StatusGone:
		return fmt.Errorf("%s失败: 文件会话已失效", operation)
	case http.StatusConflict:
		return fmt.Errorf("%s失败: 文件会话状态冲突", operation)
	case http.StatusUnprocessableEntity:
		return fmt.Errorf("%s失败: 文件大小或校验和不匹配", operation)
	default:
		return fmt.Errorf("%s失败: %w", operation, err)
	}
}
