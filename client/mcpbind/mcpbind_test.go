package mcpbind

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/latebit-io/demarkus/client/marktools"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func call(args map[string]any) *mcp.CallToolRequest {
	return &mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}}
}

func text(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("content = %+v, want one item", res.Content)
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want text", res.Content[0])
	}
	return tc.Text
}

// Every binding refuses its required arguments by name, in argument order.
func TestRequiredArgumentsAreNamed(t *testing.T) {
	tests := []struct {
		name string
		bind func(*mcp.CallToolRequest) error
		args map[string]any
		want string
	}{
		{"url", func(r *mcp.CallToolRequest) error { _, err := URL(r); return err }, nil, "url is required"},
		{"blank url", func(r *mcp.CallToolRequest) error { _, err := URL(r); return err }, map[string]any{"url": " "}, "url is required"},
		{"fetch", func(r *mcp.CallToolRequest) error { _, err := Fetch(r); return err }, nil, "url is required"},
		{"explore", func(r *mcp.CallToolRequest) error { _, err := Explore(r); return err }, nil, "url is required"},
		{"list", func(r *mcp.CallToolRequest) error { _, err := List(r); return err }, nil, "url is required"},
		{"lookup url", bindLookup, map[string]any{"url": 3, "query": "q"}, "url must be a string"},
		{"lookup scope", bindLookup, map[string]any{"url": " ", "scope": "/docs/", "query": "q"}, `unknown argument "scope": name where to look in url`},
		{"lookup limit", bindLookup, map[string]any{"limit": -1, "query": "q"}, "limit must be at least 1"},
		{"lookup query", bindLookup, map[string]any{"url": "/"}, "query is required"},
		{"wordings string", bindLookup, map[string]any{"query": "gate", "wordings": "door"}, "wordings must be an array of strings"},
		{"wordings number", bindLookup, map[string]any{"query": "gate", "wordings": []any{"door", 3.0}}, "wordings must be an array of strings"},
		{"wordings many", bindLookup, map[string]any{"query": "gate", "wordings": []any{"door", "portal", "hatch", "entry"}}, "wordings takes at most 3"},
		{"wordings short", bindLookup, map[string]any{"query": "gate", "wordings": []any{"*"}}, "each wording must be at least 2 characters"},
		{"wordings of everything", bindLookup, map[string]any{"query": "*", "wordings": []any{"door"}}, "wordings need a subject as query, not *"},
		{"publish url", func(r *mcp.CallToolRequest) error { _, err := Publish(r); return err }, map[string]any{"body": "b"}, "url is required"},
		{"publish body", func(r *mcp.CallToolRequest) error { _, err := Publish(r); return err }, map[string]any{"url": "/x"}, "body is required"},
		{"append body", func(r *mcp.CallToolRequest) error { _, err := Append(r); return err }, map[string]any{"url": "/x"}, "body is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.bind(call(tt.args))
			if err == nil || err.Error() != tt.want {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if got := text(t, Refused(err)); got != tt.want {
				t.Errorf("Refused = %q, want %q", got, tt.want)
			}
		})
	}
}

func bindLookup(r *mcp.CallToolRequest) error {
	_, err := Lookup(r)
	return err
}

func TestLookupWordings(t *testing.T) {
	for name, tt := range map[string]struct {
		raw  any
		want []string
	}{
		"absent":              {nil, nil},
		"empty":               {[]any{}, nil},
		"kept in order":       {[]any{" shut gate ", "close"}, []string{"shut gate", "close"}},
		"repeats are dropped": {[]any{"Opening  Hours", "close", "CLOSE"}, []string{"close"}},
	} {
		args := map[string]any{"query": "opening hours"}
		if tt.raw != nil {
			args["wordings"] = tt.raw
		}
		if got, err := Lookup(call(args)); err != nil || !slices.Equal(got.Wordings, tt.want) {
			t.Errorf("%s: wordings = %q, %v; want %q", name, got.Wordings, err, tt.want)
		}
	}
}

func TestPublishVersionAndMetadata(t *testing.T) {
	args, err := Publish(call(map[string]any{"url": "/d.md", "body": "b", "expected_version": float64(3),
		"on_conflict": "fail", "metadata": map[string]any{"tags": "go", "importance": 0.9}}))
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if args.ExpectedVersion == nil || *args.ExpectedVersion != 3 || args.OnConflict != "fail" {
		t.Errorf("args = %+v, want version 3 and fail mode", args)
	}
	if args.Metadata["tags"] != "go" || args.Metadata["importance"] != "0.9" {
		t.Errorf("metadata = %v", args.Metadata)
	}

	// A missing or mistyped version stays nil for the body to refuse.
	for _, version := range []any{nil, "three"} {
		a := map[string]any{"url": "/d.md", "body": "b"}
		if version != nil {
			a["expected_version"] = version
		}
		args, err := Publish(call(a))
		if err != nil || args.ExpectedVersion != nil {
			t.Errorf("expected_version=%v: args = %+v, err = %v; want nil version", version, args, err)
		}
	}

	_, err = Publish(call(map[string]any{"url": "/d.md", "body": "b", "expected_version": float64(1), "metadata": "tags: go"}))
	if err == nil || !strings.Contains(err.Error(), "metadata must be an object") {
		t.Errorf("non object metadata err = %v", err)
	}
	// Values reach the store as strings: numbers in plain decimal, never 1e+06.
	args, err = Publish(call(map[string]any{"url": "/d.md", "body": "b", "metadata": map[string]any{"tags": "go", "retention": float64(1000000), "importance": 0.7, "pinned": true}}))
	if err != nil || args.Metadata["retention"] != "1000000" || args.Metadata["importance"] != "0.7" || args.Metadata["pinned"] != "true" || args.Metadata["tags"] != "go" {
		t.Errorf("metadata = %+v, err = %v", args.Metadata, err)
	}
	if _, err = Publish(call(map[string]any{"url": "/d.md", "body": "b", "metadata": map[string]any{"rel-sees": []any{"/x.md"}}})); err == nil || !strings.Contains(err.Error(), "metadata.rel-sees must be a string, number or boolean") {
		t.Errorf("array metadata err = %v", err)
	}
}

func TestDefaults(t *testing.T) {
	list, err := List(call(map[string]any{"url": "/", "page_size": float64(7)}))
	if err != nil || list.IncludeArchived || list.Cursor != "" || list.PageSize != float64(7) {
		t.Errorf("List = %+v, %v", list, err)
	}
	appendArgs, err := Append(call(map[string]any{"url": "/d.md", "body": "b"}))
	if err != nil || appendArgs.ExpectedVersion != 0 {
		t.Errorf("Append = %+v, %v; want version 0 for the body to resolve", appendArgs, err)
	}
	explore, err := Explore(call(map[string]any{"url": "/d.md"}))
	if err != nil || explore.Relations != nil || explore.Depth != 0 {
		t.Errorf("Explore = %+v, %v; want no relations page and no crawl unless asked", explore, err)
	}
	for _, url := range []any{nil, "", "  "} {
		lookup, err := Lookup(call(map[string]any{"url": url, "query": "q"}))
		if err != nil || lookup.URL != "" {
			t.Errorf("Lookup(url %q) = %+v, %v; want no url for the surface to default", url, lookup, err)
		}
	}
	lookup, err := Lookup(call(map[string]any{"url": "/", "query": "q", "limit": float64(4), "match": "body", "budget": float64(1)}))
	if err != nil || lookup.Limit != 4 || lookup.Match != "body" || lookup.Budget <= 0 {
		t.Errorf("Lookup = %+v, %v", lookup, err)
	}
}

func TestResultMapsErrorAndText(t *testing.T) {
	if res := Result(marktools.Result{Text: "ok"}); res.IsError || text(t, res) != "ok" {
		t.Errorf("Result(ok) = %+v", res)
	}
	if res := Result(marktools.Result{Text: "no", IsError: true}); !res.IsError || text(t, res) != "no" {
		t.Errorf("Result(error) = %+v", res)
	}
}

func TestMetadataArgument(t *testing.T) {
	object := map[string]any{"tags": "go"}
	tests := []struct {
		name    string
		args    map[string]any
		want    map[string]string
		wantErr bool
	}{
		{"absent", map[string]any{}, nil, false},
		{"null", map[string]any{"metadata": nil}, nil, false},
		{"object", map[string]any{"metadata": object}, map[string]string{"tags": "go"}, false},
		{"string", map[string]any{"metadata": "tags: go"}, nil, true},
		{"array", map[string]any{"metadata": []any{"go"}}, nil, true},
		{"scalars", map[string]any{"metadata": map[string]any{"importance": 0.7, "pinned": true}}, map[string]string{"importance": "0.7", "pinned": "true"}, false},
		{"nested", map[string]any{"metadata": map[string]any{"tags": []any{"go"}}}, nil, true},
		{"null value", map[string]any{"metadata": map[string]any{"tags": nil}}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := metadata(tt.args)
			if (err != nil) != tt.wantErr || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("metadata = %v, %v; want %v, error=%v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestClientName(t *testing.T) {
	s := mcpserver.NewMCPServer("test", "0.1.0")
	named := mcpserver.NewInProcessSession("named", nil)
	named.SetClientInfo(mcp.Implementation{Name: "claude-code", Version: "1.0"})
	for name, tt := range map[string]struct {
		ctx  context.Context
		want string
	}{
		"client name from the session": {s.WithContext(context.Background(), named), "claude-code"},
		"no session":                   {context.Background(), "unknown"},
		"empty client name":            {s.WithContext(context.Background(), mcpserver.NewInProcessSession("bare", nil)), "unknown"},
	} {
		if got := ClientName(tt.ctx); got != tt.want {
			t.Errorf("%s: ClientName = %q, want %q", name, got, tt.want)
		}
	}
}

func TestArchiveExpectedDocs(t *testing.T) {
	archive, err := Archive(call(map[string]any{"url": "/d/", "recursive": true, "expected_docs": float64(3)}))
	if err != nil || !archive.Recursive || archive.ExpectedDocs != 3 {
		t.Errorf("Archive = %+v, %v", archive, err)
	}
	for _, bad := range []any{float64(0.5), float64(-1), float64(1 << 63), "3"} {
		if _, err := Archive(call(map[string]any{"url": "/d/", "expected_docs": bad})); err == nil || !strings.Contains(err.Error(), "expected_docs must be a non-negative integer") {
			t.Errorf("expected_docs %v err = %v", bad, err)
		}
	}
}
