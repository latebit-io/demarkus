package links

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/latebit-io/demarkus/protocol/mdoutline"
)

// Section selects a document heading from a Mark address.
func Section(raw, body string) (string, error) {
	if !strings.Contains(raw, "#") {
		return body, nil
	}
	u, err := url.Parse(raw)
	if err != nil || strings.ContainsAny(u.Fragment, "=&") {
		return "", errors.New("invalid document section")
	}
	if u.Fragment == "" {
		return body, nil
	}
	text, found := mdoutline.Section(body, u.Fragment)
	if !found {
		return "", fmt.Errorf("section #%s not found", u.Fragment)
	}
	return strings.Clone(text), nil
}

// DocumentPath returns the source path behind a versioned FETCH.
func DocumentPath(raw string, meta map[string]string) string {
	if meta["current-version"] != "" && strings.HasPrefix(path.Base(raw), "v") {
		n, err := strconv.Atoi(path.Base(raw)[1:])
		if err == nil && n > 0 && strconv.Itoa(n) == meta["version"] {
			return path.Dir(raw)
		}
	}
	return raw
}

// DocumentBase resolves relative links from the original document.
func DocumentBase(raw string, meta map[string]string) (string, error) {
	if meta["current-version"] == "" {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if _, err := ScopePath(u.Path); err != nil {
		return "", err
	}
	u.Path = DocumentPath(u.Path, meta)
	u.RawPath, u.RawFragment, u.Fragment = "", "", ""
	return u.String(), nil
}

// ResolutionBase selects the base for relative links.
func ResolutionBase(raw string, meta map[string]string, directory bool) (string, error) {
	if directory {
		return DirectoryBase(raw)
	}
	return DocumentBase(raw, meta)
}
