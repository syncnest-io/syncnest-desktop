package service

import (
	"context"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	desktopv1 "github.com/syncnest-io/syncnest-desktop/pkg/proto/syncnest/desktop/v1"
	"golang.org/x/crypto/chacha20poly1305"
)

const chunkSize int64 = 4 << 20
const tagSize = chacha20poly1305.Overhead
const encryptedMedia = "application/octet-stream"

type fileMetadata struct {
	Key                   []byte
	Size                  int64
	Hash, Media, WireHash string
	Modified              time.Time
}

func wireSize(size int64) int64 { return size + max(1, (size+chunkSize-1)/chunkSize)*tagSize }

// A fresh key is used for each immutable snapshot, including empty files.
func chunkParams(start, size int64) ([]byte, []byte) {
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	binary.BigEndian.PutUint64(nonce[16:], uint64(start/chunkSize))
	return nonce, binary.BigEndian.AppendUint64([]byte("syncnest/v1/chunk"), uint64(size))
}

func encryptSnapshot(ctx context.Context, in io.Reader, out io.Writer, m *fileMetadata) error {
	a, err := chacha20poly1305.NewX(m.Key)
	if err != nil {
		return err
	}
	plain, wire := sha256.New(), sha256.New()
	buf := make([]byte, chunkSize+tagSize)
	for start := int64(0); ; start += chunkSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(chunkSize, m.Size-start)
		if _, err = io.ReadFull(in, buf[:n]); err != nil {
			return err
		}
		plain.Write(buf[:n])
		nonce, aad := chunkParams(start, m.Size)
		block := a.Seal(buf[:0], nonce, buf[:n], aad)
		wire.Write(block)
		if _, err = out.Write(block); err != nil {
			return err
		}
		if start+n == m.Size {
			break
		}
	}
	if n, err := in.Read(buf[:1]); n != 0 || err != io.EOF || fmt.Sprintf("%x", plain.Sum(nil)) != m.Hash {
		return errors.New("文件已在加密期间更改，请重新上传")
	}
	m.WireHash = fmt.Sprintf("%x", wire.Sum(nil))
	return nil
}

func (c *folderCipher) fileInfo(data []byte) (fileMetadata, error) {
	var m fileMetadata
	if len(data) < 41 || len(data) > 4096 || data[0] != 1 {
		return m, errIntegrity
	}
	raw, err := unseal(c.key, "metadata", data[1:])
	if err != nil || json.Unmarshal(raw, &m) != nil || len(m.Key) != 32 || m.Size < 0 || m.Size > 1<<60 || len(m.Hash) != 64 || len(m.WireHash) != 64 {
		return m, errIntegrity
	}
	return m, nil
}

func (c *folderCipher) entry(e *desktopv1.DriveEntry) (remoteDirectoryEntry, error) {
	result := remoteEntryFromProto(e)
	if c == nil {
		if len(e.GetEncryptedMetadata()) > 0 {
			return remoteDirectoryEntry{}, errIntegrity
		}
		return result, nil
	}
	var err error
	result.Name, err = c.path(result.Name, true)
	if err != nil || result.Name == "" {
		return remoteDirectoryEntry{}, errIntegrity
	}
	if result.IsDirectory {
		return result, nil
	}
	m, err := c.fileInfo(e.GetEncryptedMetadata())
	if err != nil || m.WireHash != result.ContentHash || wireSize(m.Size) != result.Size {
		return remoteDirectoryEntry{}, errIntegrity
	}
	result.WireHash = m.WireHash
	result.ContentHash, result.Size, result.ModifiedAt = m.Hash, m.Size, m.Modified
	return result, nil
}

type snapshot struct {
	path     string
	metadata []byte
	fileMetadata
}

func (s snapshot) discard() { _ = os.Remove(s.path); _ = os.Remove(s.path + ".meta") }

// Interrupted transfers reuse the exact bytes and metadata accepted by PrepareUpload.
func (c *folderCipher) snapshot(ctx context.Context, dir string, node *uploadNode, hash, media string, baseline entrySyncBaseline) (snapshot, error) {
	var snap snapshot
	if err := os.MkdirAll(dir, 0700); err != nil {
		return snap, err
	}
	id := hmac.New(sha256.New, c.key)
	fmt.Fprintf(id, "syncnest/v1/cache/%s/%d/%s/%d/%s", baseline.RemoteEntryID, baseline.RemoteRevision, hash, node.modifiedAt.UnixNano(), node.Path)
	snap.path = filepath.Join(dir, fmt.Sprintf("%x", id.Sum(nil)))
	if data, err := os.ReadFile(snap.path + ".meta"); err == nil {
		m, err := c.fileInfo(data)
		if err == nil && m.Hash == hash && m.Size == node.size && m.Modified.Equal(node.modifiedAt) {
			if digest, err := hashFile(snap.path); err == nil && digest == m.WireHash {
				snap.metadata, snap.fileMetadata = data, m
				return snap, nil
			}
		}
	}
	in, err := os.Open(node.Path)
	if err != nil {
		return snap, err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dir, "snapshot-*")
	if err != nil {
		return snap, err
	}
	defer os.Remove(tmp.Name())
	snap.fileMetadata = fileMetadata{Key: randomKey(), Size: node.size, Hash: hash, Media: media, Modified: node.modifiedAt}
	err = encryptSnapshot(ctx, in, tmp, &snap.fileMetadata)
	closeErr := tmp.Close()
	if err != nil {
		return snap, err
	}
	if closeErr != nil {
		return snap, closeErr
	}
	encoded, err := json.Marshal(snap.fileMetadata)
	if err != nil {
		return snap, err
	}
	data, err := seal(c.key, "metadata", encoded)
	if err != nil {
		return snap, err
	}
	snap.metadata = append([]byte{1}, data...)
	if err = os.Rename(tmp.Name(), snap.path); err != nil {
		return snap, err
	}
	if err = os.WriteFile(snap.path+".meta", snap.metadata, 0600); err != nil {
		snap.discard()
		return snap, err
	}
	return snap, nil
}

type chunkWriter struct {
	dst         io.Writer
	a           cipher.AEAD
	start, size int64
	buf         []byte
	done        bool
}

func newChunkWriter(dst io.Writer, m fileMetadata, offset int64) (*chunkWriter, error) {
	if offset < 0 || offset > m.Size || offset%chunkSize != 0 {
		return nil, errDownloadRestart
	}
	a, err := chacha20poly1305.NewX(m.Key)
	if err != nil {
		return nil, err
	}
	return &chunkWriter{dst: dst, a: a, start: offset, size: m.Size, buf: make([]byte, 0, min(chunkSize, m.Size-offset)+tagSize)}, nil
}

func (w *chunkWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		if w.done {
			return total, errIntegrity
		}
		length := int(min(chunkSize, w.size-w.start)) + tagSize
		n := min(length-len(w.buf), len(p))
		w.buf = append(w.buf, p[:n]...)
		p = p[n:]
		total += n
		if len(w.buf) == length {
			nonce, aad := chunkParams(w.start, w.size)
			plain, err := w.a.Open(w.buf[:0], nonce, w.buf, aad)
			if err != nil {
				return total, errIntegrity
			}
			written, err := w.dst.Write(plain)
			if err != nil {
				return total, err
			}
			if written != len(plain) {
				return total, io.ErrShortWrite
			}
			w.start += int64(written)
			w.done = w.start == w.size
			w.buf = w.buf[:0]
		}
	}
	return total, nil
}

func plainProgress(fn transferProgress, size int64) transferProgress {
	if fn == nil {
		return nil
	}
	return func(path string, done, total int64, speed float64) {
		done -= done / (chunkSize + tagSize) * tagSize
		fn(path, min(done, size), size, speed)
	}
}
