package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
	"github.com/zalando/go-keyring"
)

func TestEncryptedRootRecovery(t *testing.T) {
	keyring.MockInit()
	code := base64.RawURLEncoding.EncodeToString(randomKey())
	envelope, c, err := makeEnvelope(nil, code)
	if err != nil {
		t.Fatal(err)
	}
	other, otherCipher, err := makeEnvelope(envelope, "")
	if err != nil || !bytes.Equal(other[:73], envelope[:73]) || bytes.Equal(c.key, otherCipher.key) {
		t.Fatal("expected independent folder keys", err)
	}
	path := "资料/相册/假期.png"
	wire, err := c.path(path, false)
	if err != nil || strings.Contains(wire, "相册") {
		t.Fatal("path exposed", err)
	}
	if _, err = otherCipher.path(wire, true); err == nil {
		t.Fatal("accepted wrong folder key")
	}
	keyring.MockInit()
	var vault keyVault
	if err = vault.pin("12", envelope); err != nil {
		t.Fatal(err)
	}
	if _, err = vault.cipher("12"); !errors.Is(err, errLocked) {
		t.Fatal("expected locked folder")
	}
	if vault.unlock("12", base64.RawURLEncoding.EncodeToString(randomKey())) == nil {
		t.Fatal("accepted invalid recovery code")
	}
	if err = vault.unlock("12", code); err != nil {
		t.Fatal(err)
	}
	recovered, err := vault.cipher("12")
	if err != nil {
		t.Fatal(err)
	}
	if name, err := recovered.path(wire, true); err != nil || name != path {
		t.Fatal(name, err)
	}
	if vault.pin("12", nil) == nil || vault.pin("12", []byte{1}) == nil {
		t.Fatal("accepted key substitution or downgrade")
	}
	rotated, err := vault.rotate("12")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(rotated, envelope) {
		t.Fatal("folder key envelope did not rotate")
	}
	if _, err := vault.cipher("12"); err != nil {
		t.Fatal("rotated folder did not unlock: ", err)
	}
}

func TestEncryptedTransfer(t *testing.T) {
	keyring.MockInit()
	code := base64.RawURLEncoding.EncodeToString(randomKey())
	env, _, err := makeEnvelope(nil, code)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{0, 25, int(chunkSize), int(chunkSize) + 33} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			plain := bytes.Repeat([]byte("q"), size)
			path := filepath.Join(t.TempDir(), "家庭录像.mp4")
			if err := os.WriteFile(path, plain, 0600); err != nil {
				t.Fatal(err)
			}
			server := &uploadTestDesktopService{wantToken: "access-token"}
			sender := newUploadTestRegistrar(t, server)
			sender.cacheDir = t.TempDir()
			if err := sender.vault.pin("42", env); err != nil {
				t.Fatal(err)
			}
			result, err := sender.UploadEntry(t.Context(), "42", "", path, true, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(plain))
			if result.Synced[0].Remote.ContentHash != digest {
				t.Fatal("incorrect local baseline")
			}
			file := server.files[0]
			if file.name == filepath.Base(path) || file.ContentHash == digest || file.mediaType != encryptedMedia || bytes.Equal(file.content, plain) || bytes.Contains(file.metadata, []byte(digest)) {
				t.Fatal("plaintext escaped")
			}
			if int64(len(file.content)) != wireSize(int64(size)) {
				t.Fatal("incorrect encrypted length")
			}
			keyring.MockInit()
			service := &downloadTestDesktopService{wantToken: "access-token", downloadURL: "/files/downloads/1", entry: &desktopv1.DriveEntry{Id: "1", Revision: 1, Name: file.name, Kind: "file", ContentHash: file.ContentHash, Size: file.size, EncryptedMetadata: file.metadata}}
			receiver := newServerFolderRegistrar(newTestDesktopTransport(t, service), func() string { return "access-token" })
			if err = receiver.vault.pin("42", env); err != nil {
				t.Fatal(err)
			}
			if err = receiver.vault.unlock("42", code); err != nil {
				t.Fatal(err)
			}
			receiver.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				data := file.content
				status := http.StatusOK
				header := http.Header{}
				if req.Header.Get("Range") != "" {
					start := chunkSize + tagSize
					if req.Header.Get("Range") != fmt.Sprintf("bytes=%d-", start) {
						return nil, errors.New("incorrect ciphertext offset")
					}
					header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
					data = data[start:]
					status = http.StatusPartialContent
				}
				return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(data)), Request: req}, nil
			})}
			var dst bytes.Buffer
			download := func(offset int64) error {
				_, err := receiver.DownloadFile(t.Context(), "42", filepath.Base(path), &dst, offset, nil, nil)
				return err
			}
			if err := download(0); err != nil || !bytes.Equal(dst.Bytes(), plain) {
				t.Fatal("download", err)
			}
			if size > int(chunkSize) {
				dst.Reset()
				dst.Write(plain[:chunkSize])
				if err := download(chunkSize); err != nil || !bytes.Equal(dst.Bytes(), plain) {
					t.Fatal("resume", err)
				}
			}
			dst.Reset()
			file.content[0] ^= 1
			if err := download(0); err == nil || dst.Len() != 0 {
				t.Fatal("unauthenticated chunk accepted")
			}
			service.entry.EncryptedMetadata[2] ^= 1
			if err := download(0); err == nil {
				t.Fatal("modified metadata accepted")
			}
		})
	}
}

func TestEncryptedSnapshotRetry(t *testing.T) {
	dir := t.TempDir()
	c, err := newCipher(randomKey())
	if err != nil {
		t.Fatal(err)
	}
	node := &uploadNode{Path: filepath.Join(dir, "source"), size: 4, modifiedAt: time.Now()}
	if err = os.WriteFile(node.Path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, media, err := inspectUploadFile(node)
	if err != nil {
		t.Fatal(err)
	}
	first, err := c.snapshot(t.Context(), dir, node, hash, media, entrySyncBaseline{})
	if err != nil {
		t.Fatal(err)
	}
	retry, err := c.snapshot(t.Context(), dir, node, hash, media, entrySyncBaseline{})
	if err != nil || !bytes.Equal(first.metadata, retry.metadata) {
		t.Fatal("resume changed ciphertext", err)
	}
	first.discard()
	fresh, err := c.snapshot(t.Context(), dir, node, hash, media, entrySyncBaseline{})
	if err != nil || fresh.WireHash == first.WireHash {
		t.Fatal("new snapshot reused file key", err)
	}
}

func TestEncryptedRootOverlap(t *testing.T) {
	s := newTestFolderService(t, t.TempDir())
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.folders.UpsertFolder(Folder{RemoteFolderID: "42", Name: "root", Path: parent, KeyEnvelope: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.registerFolder(child, nil); err == nil {
		t.Fatal("accepted nested plaintext folder")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(child, alias); err != nil {
		t.Skip(err)
	}
	if _, err := s.registerFolder(alias, nil); err == nil {
		t.Fatal("accepted nested folder through symlink")
	}
}

type encryptedVariantService struct {
	desktopv1.UnimplementedDesktopServiceHandler
	put  *desktopv1.PutBlobVariantRequest
	path string
}

func (s *encryptedVariantService) PutBlobVariant(_ context.Context, req *desktopv1.PutBlobVariantRequest) (*desktopv1.PutBlobVariantResponse, error) {
	s.put = req
	return &desktopv1.PutBlobVariantResponse{Variant: req.Variant, MediaType: req.MediaType}, nil
}

func (s *encryptedVariantService) GetBlobVariant(_ context.Context, req *desktopv1.GetBlobVariantRequest) (*desktopv1.GetBlobVariantResponse, error) {
	s.path = req.RelativePath
	return &desktopv1.GetBlobVariantResponse{Variant: req.Variant, Content: s.put.Content, MediaType: s.put.MediaType}, nil
}

func TestEncryptedThumbnail(t *testing.T) {
	keyring.MockInit()
	env, _, err := makeEnvelope(nil, base64.RawURLEncoding.EncodeToString(randomKey()))
	if err != nil {
		t.Fatal(err)
	}
	server := &encryptedVariantService{}
	r := newServerFolderRegistrar(newTestDesktopTransport(t, server), func() string { return "test" })
	if err = r.vault.pin("42", env); err != nil {
		t.Fatal(err)
	}
	variant := blobVariant{FolderID: "42", Name: "grid-v1", MediaType: "image/png", Content: []byte("profile picture"), Width: 100, Height: 80}
	if err = r.PutBlobVariant(t.Context(), "7", 1, variant); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetBlobVariant(t.Context(), "42", "media/avatar.png", "grid-v1")
	if err != nil || got.Width != 100 || !bytes.Equal(variant.Content, got.Content) {
		t.Fatal("thumbnail", err)
	}
	if server.put.EncryptionVersion != 1 || server.put.MediaType != encryptedMedia || server.put.Width != 0 || bytes.Contains(server.put.Content, variant.Content) || strings.Contains(server.path, "avatar") {
		t.Fatal("thumbnail exposed")
	}
}
