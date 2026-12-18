package history

import (
	"context"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/fetch"
	"github.com/latebit-io/demarkus/client/fetchtest"
	"github.com/latebit-io/demarkus/protocol"
)

func TestStoredHistory(t *testing.T) {
	const path = "/docs/test (2).md"
	for _, bad := range []string{"", "chain", "count", "link", "order"} {
		resp := fetchtest.Versions(path, 3).Response
		switch bad {
		case "chain":
			resp.Metadata["chain-valid"] = "false"
		case "count":
			resp.Metadata["total"] = "5"
		case "link":
			resp.Body = strings.Replace(resp.Body, "/v1)", "/v8)", 1)
		case "order":
			resp.Body = strings.Replace(resp.Body, "[v2]", "[v3]", 1)
		}
		versions, err := Parse(path, resp)
		if (err == nil) != (bad == "") {
			t.Fatalf("%q: %v %v", bad, versions, err)
		}
	}
}

func TestCompareRetainedVersions(t *testing.T) {
	client := fetchtest.Client{
		FetchFn: fetchtest.History("/a.md", map[string]string{"modified": "2026-01-01T00:00:00Z"}, "# A\n", "# B\n", "# C\n"),
		VersionsFn: func(context.Context, fetch.VersionsRequest) (fetch.Result, error) {
			return fetchtest.Versions("/a.md", 3), nil
		},
	}
	req := fetch.VersionsRequest{Host: "world", Path: "/a.md"}
	got, err := Compare(t.Context(), &client, req, Pair{})
	if err != nil || !strings.Contains(got.Diff, "-# B\n+# C\n") || got.From.Version != 2 || got.To.Version != 3 {
		t.Fatalf("wrong comparison: %v %+v", err, got)
	}
	if _, err := Compare(t.Context(), &client, req, Pair{3, 1}); err == nil {
		t.Fatal("accepted reverse diff")
	}
	client.FetchFn = func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
		return fetchtest.Refused(protocol.StatusNotFound, "missing"), nil
	}
	if _, err := Compare(t.Context(), &client, req, Pair{1, 2}); err == nil {
		t.Fatal("accepted missing revision")
	}
}

func TestVersionsUseCanonicalRequestPath(t *testing.T) {
	resp := fetchtest.Versions("/docs/a.md", 2).Response
	for _, p := range []string{"/docs/./a.md", "//docs//a.md"} {
		if _, err := Parse(p, resp); err != nil {
			t.Fatalf("%q: %v", p, err)
		}
	}
	if _, err := Parse("/other/../docs/a.md", resp); err == nil {
		t.Fatal("accepted traversal")
	}
}

func TestDiffRejectsBinaryNotices(t *testing.T) {
	src := &fetchtest.Client{
		VersionsFn: func(_ context.Context, r fetch.VersionsRequest) (fetch.Result, error) {
			return fetchtest.Versions(r.Path, 2), nil
		},
		FetchFn: func(context.Context, fetch.FetchRequest) (fetch.Result, error) {
			res := fetchtest.Head("Binary document", 1, map[string]string{"modified": "2026-01-01T00:00:00Z"})
			res.BinaryNotice = true
			return res, nil
		},
	}
	for _, kind := range []string{"notice", "bytes"} {
		if kind == "bytes" {
			src.FetchFn = fetchtest.History("/image.bin", map[string]string{"modified": "2026-01-01T00:00:00Z"}, "\xff", "text")
		}
		_, err := Compare(t.Context(), src, fetch.VersionsRequest{Path: "/image.bin"}, Pair{})
		if err == nil || !strings.Contains(err.Error(), "binary") {
			t.Fatalf("%s: unexpected error: %v", kind, err)
		}
	}
}

func TestCompareIgnoresPublisherBinaryModeForText(t *testing.T) {
	src := &fetchtest.Client{
		FetchFn: fetchtest.History("/docs/a.md", map[string]string{"modified": "2026-01-01T00:00:00Z", "mode": "binary"}, "Old\n", "New\n"),
		VersionsFn: func(_ context.Context, r fetch.VersionsRequest) (fetch.Result, error) {
			return fetchtest.Versions(r.Path, 2), nil
		},
	}
	comparison, err := Compare(t.Context(), src, fetch.VersionsRequest{Path: "/docs/a.md"}, Pair{})
	if err != nil || !strings.Contains(comparison.Diff, "-Old\n+New\n") || comparison.After["mode"] != "binary" {
		t.Fatalf("text diff: %+v %v", comparison, err)
	}
}
