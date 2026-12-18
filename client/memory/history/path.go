package history

import (
	"context"
	"fmt"
	"strings"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/listwalk"
	"github.com/latebit-io/demarkus/protocol"
)

// ResolveDocument distinguishes an index alias from an ordinary file.
func ResolveDocument(ctx context.Context, r listwalk.Lister, doc fetch.VersionsRequest) (string, error) {
	host, raw, token := doc.Host, doc.Path, doc.Token
	if strings.HasSuffix(raw, "/") {
		return raw + "index.md", nil
	}
	req := fetch.ListRequest{Host: host, Path: raw + "/", Token: token, PageSize: 1}
	result, err := r.List(ctx, req)
	if err != nil {
		return "", err
	}
	resp := result.Response
	if resp.Status == protocol.StatusNotFound {
		return raw, nil
	}
	if resp.Status != protocol.StatusOK {
		return "", fmt.Errorf("check directory %s: %s", raw, resp.Refusal())
	}
	if _, err := fetch.ParseListPageMetadata(resp); err != nil {
		return "", err
	}
	return raw + "/index.md", nil
}
