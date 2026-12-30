package knowledge

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/docframe"
	"github.com/latebit-io/demarkus/protocol/hiddentext"
	"github.com/latebit-io/demarkus/protocol/links"
	"github.com/latebit-io/demarkus/protocol/mdoutline"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
)

// Request selects one read operation.
type Request struct {
	Action, Target, Cursor, Match, Scope, Filter string
	LoginID                                      string
	Limit                                        int
	IncludeArchived, Verbose                     bool
}

func (r Request) tool() (name string, args map[string]any, err error) {
	args = map[string]any{}
	switch r.Action {
	case "worlds":
		return "mark_worlds", args, nil
	case "search", "lookup":
		if r.Verbose {
			args["verbose"] = true
		}
		if r.Action == "lookup" {
			target, err := worldURL(r.Scope, false)
			if err != nil {
				return "", nil, err
			}
			args["url"], args["verbose"] = target.String(), true
		} else if r.Scope != "" {
			if err := protocol.ValidateRequestPath(r.Scope); err != nil {
				return "", nil, fmt.Errorf("search scope: %w", err)
			}
			args["url"] = (&url.URL{Path: r.Scope}).String()
		}
		if strings.TrimSpace(r.Target) == "" {
			return "", nil, errors.New("enter a search query")
		}
		args["query"] = r.Target
		if r.Limit < 0 || r.Limit > 1000 {
			return "", nil, errors.New("search limit must be between 1 and 1000")
		}
		if r.Limit != 0 {
			args["limit"] = r.Limit
		}
		if r.Match != "" {
			if r.Match != protocol.MatchCatalog && r.Match != protocol.MatchBody {
				return "", nil, errors.New("search match must be catalog or body")
			}
			args["match"] = r.Match
		}
		if r.Filter != "" {
			args["filter"] = r.Filter
		}
		return "mark_lookup", args, nil
	case "fetch", "versions", "list":
		target, err := worldURL(r.Target, r.Action == "fetch")
		if err != nil {
			return "", nil, err
		}
		args["url"] = target.String()
		switch r.Action {
		case "fetch":
			args["force"] = true
		case "list":
			if r.Cursor != "" {
				args["cursor"] = r.Cursor
			}
			if r.IncludeArchived {
				args["include_archived"] = true
			}
			if r.Limit != 0 {
				if r.Limit < 1 || r.Limit > protocol.MaxListPageSize {
					return "", nil, fmt.Errorf("page-size must be between 1 and %d", protocol.MaxListPageSize)
				}
				args["page_size"] = r.Limit
			}
		}
		return "mark_" + r.Action, args, nil
	default:
		return "", nil, fmt.Errorf("unknown Knowledge command %q", r.Action)
	}
}

func worldURL(raw string, section bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "mark" || u.Hostname() == "" || u.Host != u.Hostname() || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(u.Fragment, "=&") || (!section && u.Fragment != "") {
		return nil, errors.New("expected mark://world/path without credentials, port or query")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	if _, err := links.ScopePath(u.Path); err != nil {
		return nil, err
	}
	return u, nil
}

func readPage(ctx context.Context, c *client.Client, tool string, args map[string]any) (string, error) {
	if tool == "mark_fetch" {
		target, ok := args["url"].(string)
		if !ok {
			return "", errors.New("missing Knowledge document URL")
		}
		return document(ctx, c, target)
	}
	text, err := callTool(ctx, c, tool, args)
	if err != nil {
		return "", err
	}
	status, _, _ := strings.Cut(text, "\n")
	if status != "status: ok" && (tool != "mark_lookup" || status != "status: partial") {
		return "", fmt.Errorf("%s: %s", tool, hiddentext.Reveal(strings.TrimSpace(text)))
	}
	return text, nil
}

func callTool(ctx context.Context, c *client.Client, tool string, args map[string]any) (string, error) {
	var req mcp.CallToolRequest
	req.Params.Name = tool
	req.Params.Arguments = args
	result, err := c.CallTool(ctx, req)
	if err != nil {
		return "", err
	}
	if len(result.Content) != 1 {
		return "", errors.New("expected one Knowledge tool result")
	}
	content, ok := mcp.AsTextContent(result.Content[0])
	if !ok {
		return "", errors.New("expected Knowledge text")
	}
	if result.IsError {
		return "", errors.New(hiddentext.Reveal(content.Text))
	}
	return content.Text, nil
}

func localSection(u *url.URL) string {
	if u.EscapedFragment() == u.Fragment {
		return ""
	}
	anchor := u.Fragment
	u.Fragment = ""
	return anchor
}

func document(ctx context.Context, c *client.Client, target string) (string, error) {
	u, err := worldURL(target, true)
	if err != nil {
		return "", err
	}
	localAnchor := localSection(u)
	target = u.String()
	var req mcp.ReadResourceRequest
	req.Params.URI = target
	result, err := c.ReadResource(ctx, req)
	if err != nil {
		return "", err
	}
	if len(result.Contents) != 1 {
		return "", errors.New("expected one Knowledge document")
	}
	doc, ok := mcp.AsTextResourceContents(result.Contents[0])
	if !ok || doc.URI != target {
		return "", errors.New("unexpected Knowledge resource")
	}
	return resourceText(doc.Text, localAnchor)
}

func resourceText(raw, anchor string) (string, error) {
	open, body, ok := strings.Cut(raw, "\n")
	if ok && strings.HasPrefix(open, "<doc-") && docframe.HasFrame(open) {
		closeTag := "</" + open[1:] + "\n"
		if text, flags, ok := strings.CutLast(body, closeTag); ok {
			if unpadded, ok := strings.CutSuffix(text, "\n"); ok && flags == "" && docframe.Frame(unpadded) == raw {
				text = unpadded
			}
			return resourceSection(text, flags, anchor)
		}
	}
	return resourceSection(raw, "", anchor)
}

func resourceSection(text, flags, anchor string) (string, error) {
	if anchor != "" {
		section, ok := mdoutline.Section(text, anchor)
		if !ok {
			return "", fmt.Errorf("section #%s not found", anchor)
		}
		text = strings.Clone(section)
	}
	return text + flags, nil
}
