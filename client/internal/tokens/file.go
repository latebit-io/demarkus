package tokens

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ReadFile reads a single Soul credential from a regular file.
func ReadFile(path string) (token string, err error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("invalid Soul token path")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	const limit = 1 << 16
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", errors.New("expected a regular Soul token file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return "", err
	}
	token = strings.TrimSpace(string(raw))
	if len(raw) > limit || token == "" || strings.ContainsAny(token, "\n\r") {
		return "", errors.New("invalid Soul token file")
	}
	return strings.Clone(token), nil
}
