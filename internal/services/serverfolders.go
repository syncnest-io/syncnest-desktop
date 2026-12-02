package services

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	syncnestv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	serverURLEnv         = "SYNCNEST_SERVER_URL"
	accessTokenEnv       = "SYNCNEST_ACCESS_TOKEN"
	defaultServerURL     = "http://127.0.0.1:8081"
	serverRequestTimeout = 15 * time.Second
)

type folderRegistrar interface {
	AddFolder(ctx context.Context, name string, modifiedAt time.Time) error
}

type serverFolderRegistrar struct {
	client      syncnestv1.DesktopServiceClient
	accessToken func() string
}

func newServerFolderRegistrarFromEnvironment() *serverFolderRegistrar {
	baseURL := strings.TrimSpace(os.Getenv(serverURLEnv))
	if baseURL == "" {
		baseURL = defaultServerURL
	}
	httpClient := &http.Client{Timeout: serverRequestTimeout}
	transport := connecthttp.NewTransport(httpClient, strings.TrimRight(baseURL, "/"))
	return newServerFolderRegistrar(transport, func() string {
		return os.Getenv(accessTokenEnv)
	})
}

func newServerFolderRegistrar(transport connect.Transport, accessToken func() string) *serverFolderRegistrar {
	return &serverFolderRegistrar{
		client:      syncnestv1.NewDesktopServiceClient(connect.NewClient(transport)),
		accessToken: accessToken,
	}
}

func (r *serverFolderRegistrar) AddFolder(ctx context.Context, name string, modifiedAt time.Time) error {
	token := strings.TrimSpace(r.accessToken())
	if token == "" {
		return errors.New("未配置 SyncNest Server 访问令牌")
	}

	requestContext, cancel := context.WithTimeout(ctx, serverRequestTimeout)
	defer cancel()
	requestContext, callInfo := connect.NewClientContext(requestContext)
	callInfo.RequestHeader().Set("Authorization", "Bearer "+token)

	response, err := r.client.AddFolder(requestContext, &syncnestv1.AddFolderRequest{
		Name:       name,
		ModifiedAt: timestamppb.New(modifiedAt),
	})
	if err != nil {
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
	if response.GetEntry() == nil {
		return errors.New("SyncNest Server 未返回已添加的文件夹")
	}
	return nil
}
