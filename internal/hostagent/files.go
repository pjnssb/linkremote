package hostagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"linkremote/internal/protocol"
)

// maxIncomingFileSize 限制单文件传输大小（16 GiB）。
const maxIncomingFileSize = int64(16) << 30

// FileTransfer 处理控制端 -> 被控端 的文件上传（浏览器拖拽文件到远程窗口）。
// 文件写入本机下载目录；分块走独立的 file DataChannel，元数据走 ctrl 通道。
type FileTransfer struct {
	agent   *Agent
	session *HostSession
	log     *slog.Logger

	mu       sync.Mutex
	incoming *incomingTransfer
	closed   bool
}

type incomingTransfer struct {
	meta     protocol.FileMetadata
	file     *os.File
	path     string
	received int64
	nextSeq  uint32
	hasher   hash.Hash
	lastSend time.Time
}

func newFileTransfer(s *HostSession) *FileTransfer {
	return &FileTransfer{agent: s.agent, session: s, log: s.agent.Log().With("component", "files")}
}

// OnControl 处理 ctrl 通道上的文件元数据消息。
func (f *FileTransfer) OnControl(typ string, raw json.RawMessage) {
	switch typ {
	case protocol.DCFileOffer:
		var meta protocol.FileMetadata
		if err := json.Unmarshal(raw, &meta); err != nil {
			return
		}
		f.handleOffer(meta)
	case protocol.DCFileBegin:
		var begin protocol.FileBegin
		if err := json.Unmarshal(raw, &begin); err != nil {
			return
		}
		f.handleBegin(begin)
	case protocol.DCFileEnd:
		f.handleEnd()
	case protocol.DCFileCancel:
		f.abort("控制端取消传输")
	case protocol.DCFileDone:
		var done protocol.FileDone
		if err := json.Unmarshal(raw, &done); err == nil && !done.OK {
			f.log.Warn("文件接收校验失败", "error", done.Error)
		}
	}
}

// OnFileFrame 处理 file 通道上的二进制分块。
func (f *FileTransfer) OnFileFrame(data []byte) {
	seq, payload, err := protocol.UnpackFileFrame(data)
	if err != nil {
		return
	}
	f.mu.Lock()
	tr := f.incoming
	if tr == nil {
		f.mu.Unlock()
		return
	}
	if tr.nextSeq == 0 && seq != 0 && tr.received == 0 {
		// 兼容首帧序号不为 0 的发送端。
		tr.nextSeq = seq
	}
	if seq != tr.nextSeq {
		f.log.Warn("文件分块序号不连续", "want", tr.nextSeq, "got", seq)
		tr.nextSeq = seq
	}
	tr.nextSeq++
	f.mu.Unlock()

	n, werr := tr.file.Write(payload)
	if werr != nil {
		f.abort("写入文件失败: " + werr.Error())
		return
	}
	total := tr.received + int64(n)
	tr.hasher.Write(payload)
	tr.received = total

	if total > maxIncomingFileSize {
		f.abort("文件超过大小限制")
		return
	}
	if time.Since(tr.lastSend) > 300*time.Millisecond {
		tr.lastSend = time.Now()
		f.sendControl(protocol.DCFileProgress, protocol.FileProgress{
			ID: tr.meta.ID, Received: total, Total: tr.meta.Size, Dir: "up",
		})
	}
	if tr.meta.Size > 0 && total >= tr.meta.Size {
		f.handleEnd()
	}
}

func (f *FileTransfer) handleOffer(meta protocol.FileMetadata) {
	if f.agent.Caps().FileTransfer == false {
		f.sendControl(protocol.DCFileReject, map[string]any{"id": meta.ID, "reason": "被控端已关闭文件传输"})
		return
	}
	if meta.Size < 0 || meta.Size > maxIncomingFileSize {
		f.sendControl(protocol.DCFileReject, map[string]any{"id": meta.ID, "reason": "文件大小超限"})
		return
	}
	f.mu.Lock()
	if f.incoming != nil {
		f.mu.Unlock()
		f.sendControl(protocol.DCFileReject, map[string]any{"id": meta.ID, "reason": "已有文件正在传输"})
		return
	}
	dir, err := ensureDownloadDir()
	if err != nil {
		f.mu.Unlock()
		f.sendControl(protocol.DCFileReject, map[string]any{"id": meta.ID, "reason": "无法创建下载目录"})
		return
	}
	name := safeFileName(meta.Name)
	path := uniquePath(dir, name)
	file, oerr := os.Create(path)
	if oerr != nil {
		f.mu.Unlock()
		f.sendControl(protocol.DCFileReject, map[string]any{"id": meta.ID, "reason": oerr.Error()})
		return
	}
	f.incoming = &incomingTransfer{meta: meta, file: file, path: path, hasher: sha256.New()}
	f.mu.Unlock()
	f.sendControl(protocol.DCFileAccept, map[string]any{"id": meta.ID, "name": filepath.Base(path)})
	f.log.Info("开始接收文件", "id", meta.ID, "name", filepath.Base(path), "size", meta.Size)
}

func (f *FileTransfer) handleBegin(begin protocol.FileBegin) {
	f.mu.Lock()
	tr := f.incoming
	if tr == nil {
		f.mu.Unlock()
		return
	}
	tr.nextSeq = 0
	if begin.Offset > 0 {
		if _, err := tr.file.Seek(begin.Offset, 0); err == nil {
			tr.received = begin.Offset
		}
	}
	f.mu.Unlock()
	f.sendControl(protocol.DCFileBegin, protocol.FileBegin{ID: begin.ID, ChunkSize: begin.ChunkSize, Offset: begin.Offset})
}

func (f *FileTransfer) handleEnd() {
	f.mu.Lock()
	tr := f.incoming
	if tr == nil {
		f.mu.Unlock()
		return
	}
	f.incoming = nil
	f.mu.Unlock()

	_ = tr.file.Sync()
	_ = tr.file.Close()
	hash := hex.EncodeToString(tr.hasher.Sum(nil))
	f.sendControl(protocol.DCFileDone, protocol.FileDone{ID: tr.meta.ID, OK: true, SHA256: hash})
	f.log.Info("文件接收完成", "name", filepath.Base(tr.path), "bytes", tr.received, "sha256", hash)
	f.agent.broadcast("file", map[string]any{"name": filepath.Base(tr.path), "path": tr.path, "size": tr.received})
}

func (f *FileTransfer) abort(reason string) {
	f.mu.Lock()
	tr := f.incoming
	f.incoming = nil
	f.mu.Unlock()
	if tr == nil {
		return
	}
	_ = tr.file.Close()
	if tr.received < tr.meta.Size {
		_ = os.Remove(tr.path)
	}
	f.sendControl(protocol.DCFileDone, protocol.FileDone{ID: tr.meta.ID, OK: false, Error: reason})
	f.log.Warn("文件传输中断", "reason", reason)
}

func (f *FileTransfer) sendControl(typ string, payload any) {
	if f.session == nil {
		return
	}
	f.session.sendControl(typ, payload)
}

// Close 关闭时清理半成品文件。
func (f *FileTransfer) Close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.abort("会话结束")
}

func safeFileName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		name = "received_file"
	}
	if len([]rune(name)) > 200 {
		name = string([]rune(name)[:200])
	}
	return name
}

func uniquePath(dir, name string) string {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	ext := filepath.Ext(name)
	p := filepath.Join(dir, name)
	if _, err := os.Stat(p); err != nil {
		return p
	}
	for i := 1; i < 10000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := os.Stat(cand); err != nil {
			return cand
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, time.Now().UnixNano(), ext))
}

func ensureDownloadDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("LINKREMOTE_DOWNLOAD_DIR")); dir != "" {
		return dir, os.MkdirAll(dir, 0o755)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	dir := filepath.Join(home, "Downloads", "LinkRemote")
	return dir, os.MkdirAll(dir, 0o755)
}
