package agent

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/string1225/remote-agent-cli/internal/protocol"
)

type workspaceImageChunk struct {
	Data       []byte `json:"data"`
	NextOffset uint64 `json:"nextOffset"`
	Size       uint64 `json:"size"`
	MIME       string `json:"mime"`
}

func workspaceImage(workspace, path string, offset uint64) (workspaceImageChunk, error) {
	var result workspaceImageChunk
	pathErr := errors.New("仅可预览来源项目工作目录内的图片")
	if !filepath.IsAbs(path) {
		return result, pathErr
	}
	relative, err := filepath.Rel(workspace, path)
	if err != nil || !filepath.IsLocal(relative) || (runtime.GOOS == "windows" && strings.Contains(relative, ":")) {
		return result, pathErr
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return result, pathErr
	}
	defer root.Close()
	info, err := root.Stat(relative)
	if err != nil || !info.Mode().IsRegular() {
		return result, pathErr
	}
	file, err := root.Open(relative)
	if err != nil {
		return result, pathErr
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxAttachmentSize {
		return result, errors.New("仅支持预览不超过 10 MiB 的普通图片文件")
	}
	size := uint64(info.Size())
	if offset >= size {
		return result, errors.New("图片大小已变更，请重新打开预览")
	}
	var header [512]byte
	count, err := file.ReadAt(header[:], 0)
	if err != nil && err != io.EOF {
		return result, errors.New("无法读取项目图片")
	}
	mime := protocol.PreviewImageType(header[:count])
	if mime == "" {
		return result, errors.New("文件内容不是支持预览的图片")
	}
	data := make([]byte, min(uint64(attachmentChunkSize), size-offset))
	if _, err = file.ReadAt(data, int64(offset)); err != nil {
		return result, errors.New("无法读取项目图片")
	}
	return workspaceImageChunk{Data: data, NextOffset: offset + uint64(len(data)), Size: size, MIME: mime}, nil
}
