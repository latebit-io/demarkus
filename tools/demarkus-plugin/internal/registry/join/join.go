// Package join registers a remote memory: a QUIC host with a token file or an
// HTTPS memory broker, as one rolled-back transaction over the catalog, the
// token file and the optional project binding.
package join

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/project"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/broker"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/catalog"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/registry/statefile"

	"github.com/latebit-io/demarkus/client/joinurl"
	"github.com/latebit-io/demarkus/tools/demarkus-plugin/internal/config"
)

// Result is the outcome of a successful /soul-join.
type Result struct {
	Slug      string
	Host      string
	Insecure  bool
	TokenFile string
	// Broker marks an HTTPS memory-broker memory (OAuth at the endpoint,
	// registered with the harness's HTTP MCP transport, never mcp-serve);
	// McpURL is then the endpoint to register.
	Broker bool
	McpURL string
}

// Memory joins a remote store with optional project binding.
func Memory(rawHost, token string, insecure bool, bindDir string) (*Result, error) {
	h := strings.TrimSpace(rawHost)
	if config.IsBrokerHost(h) {
		return memoryJoinBroker(h, token, insecure, bindDir)
	}
	return joinTarget{bindDir: bindDir}.direct(h, token, insecure)
}

// Adopt stages a separate store without changing project bindings.
func Adopt(rawHost, token string, insecure bool, oldName string) (*Result, error) {
	if !statefile.ValidSlug(oldName) {
		return nil, fmt.Errorf("invalid manual connection name")
	}
	return joinTarget{oldName: oldName}.direct(rawHost, token, insecure)
}

type joinTarget struct {
	bindDir string
	oldName string
}

func (target joinTarget) direct(rawHost, token string, insecure bool) (*Result, error) {
	j, err := joinurl.Parse(rawHost)
	if err != nil {
		return nil, err
	}
	if j.Token != "" {
		if token != "" && token != j.Token {
			return nil, fmt.Errorf("both explicit token input and a join-URL token were given; pass one")
		}
		token = j.Token
	}
	if err := statefile.ValidateField("memory token", token); err != nil {
		return nil, err
	}
	slug := catalog.DirectSlug(j.Host, target.oldName)
	if slug == "" {
		return nil, fmt.Errorf("could not derive a slug from host '%s'", j.Host)
	}
	plan, err := planJoin(config.MemoryRow{Slug: slug, Host: "mark://" + j.Host, Insecure: insecure}, token, target)
	if err != nil {
		return nil, err
	}
	if err := plan.commit(); err != nil {
		return nil, err
	}
	return &Result{Slug: slug, Host: plan.row.Host, Insecure: insecure, TokenFile: plan.row.TokenFile}, nil
}

// memoryJoinBroker joins an HTTPS memory-broker memory: /knowledge-join's
// metadata validation, but the row lands in the memories catalog (gate +
// binding apply), no token file; OAuth happens in the MCP client.
func memoryJoinBroker(rawURL, token string, insecure bool, bindDir string) (*Result, error) {
	if token != "" {
		return nil, fmt.Errorf("a memory-broker memory authenticates via OAuth in the MCP client; do not pass a token")
	}
	if insecure {
		return nil, fmt.Errorf("--insecure applies only to self-signed QUIC memories; a memory broker is joined over verified TLS")
	}
	validated, err := broker.Validate(rawURL)
	if err != nil {
		return nil, err
	}
	plan, err := planJoin(config.MemoryRow{Slug: validated.Slug, Host: validated.URL}, "", joinTarget{bindDir: bindDir})
	if err != nil {
		return nil, err
	}
	if err := plan.commit(); err != nil {
		return nil, err
	}
	return &Result{Slug: validated.Slug, Host: validated.URL, TokenFile: "-", Broker: true, McpURL: validated.McpURL}, nil
}

// joinPlan is everything one memory join commits: the catalog row (its
// TokenFile is the managed file or "-"), the token to store, the optional
// project binding, and the state files it locks.
type joinPlan struct {
	row              config.MemoryRow
	adopting         bool
	token            string // raw token to store; "" for a tokenless join
	managedTokenFile string
	bindDir          string // "" when no binding is requested
	memoriesPath     string
	bindingsPath     string
}

func planJoin(row config.MemoryRow, token string, target joinTarget) (*joinPlan, error) {
	plan := &joinPlan{row: row, token: token, bindDir: target.bindDir, adopting: target.oldName != ""}
	var err error
	if plan.memoriesPath, err = config.StatePath("souls"); err != nil {
		return nil, err
	}
	if plan.bindDir != "" || plan.adopting {
		if plan.bindingsPath, err = config.StatePath("project-souls"); err != nil {
			return nil, err
		}
	}
	if plan.managedTokenFile, err = config.StatePath("soul-" + row.Slug + ".token"); err != nil {
		return nil, err
	}
	plan.row.TokenFile = "-"
	if token != "" {
		plan.row.TokenFile = plan.managedTokenFile
	}
	return plan, nil
}

// commit applies the plan under its locks. Every multi-file registry path
// locks memories before project-memories; never reverse.
func (p *joinPlan) commit() error {
	mutate := func() error {
		mutations, replacedExternal, err := p.mutations()
		if err != nil {
			return err
		}
		if err := statefile.Apply(mutations); err != nil {
			return err
		}
		if replacedExternal != "" {
			if _, err := fmt.Fprintf(os.Stderr, "memory %s: catalog reference moved from %s to %s; the old external token file still exists\n", p.row.Slug, replacedExternal, p.managedTokenFile); err != nil {
				return fmt.Errorf("memory join committed but reporting replaced external token reference failed: %w", err)
			}
		}
		return nil
	}
	return statefile.WithLock(p.memoriesPath, func() error {
		if p.bindingsPath == "" {
			return mutate()
		}
		return statefile.WithLock(p.bindingsPath, mutate)
	})
}

// mutations prepares the ordered file writes and names the external token
// file whose catalog reference this join replaces, if any.
func (p *joinPlan) mutations() ([]statefile.Mutation, string, error) {
	if err := catalog.RejectLocalName(p.row.Slug); err != nil {
		return nil, "", err
	}
	if p.adopting {
		if err := p.requireUnusedTarget(); err != nil {
			return nil, "", err
		}
	}
	systems, err := config.ListKnowledgeSystems()
	if err != nil {
		return nil, "", err
	}
	for _, name := range systems {
		if config.SameName(name, p.row.Slug) {
			return nil, "", fmt.Errorf("slug %q already names a knowledge system", p.row.Slug)
		}
	}
	existing, exists, err := catalog.RemoteRow(p.row.Slug)
	if err != nil {
		return nil, "", err
	}
	if exists && existing.Host != p.row.Host {
		return nil, "", fmt.Errorf("memory slug '%s' is already joined for host '%s'; joining '%s' would retarget every project bound to it; remove the existing entry or join from a host with a different first label", p.row.Slug, existing.Host, p.row.Host)
	}
	replacedExternal, err := p.replacedExternalToken(existing, exists)
	if err != nil {
		return nil, "", err
	}
	rows, err := config.Records("souls")
	if err != nil {
		return nil, "", err
	}
	kept := make([]string, 0, len(rows)+1)
	for _, row := range rows {
		if config.ParseMemoryRow(row).Slug != p.row.Slug {
			kept = append(kept, row)
		}
	}
	kept = append(kept, p.row.Record())

	credential, err := p.credentialMutation()
	if err != nil {
		return nil, "", err
	}
	rowsWrite, err := statefile.Put(p.memoriesPath, []byte(strings.Join(kept, "\n")+"\n"), 0o644)
	if err != nil {
		return nil, "", err
	}
	mutations := make([]statefile.Mutation, 0, 3)
	if credential != nil && p.token != "" {
		mutations = append(mutations, *credential)
	}
	mutations = append(mutations, rowsWrite)
	if credential != nil && p.token == "" {
		mutations = append(mutations, *credential)
	}
	if p.bindDir != "" {
		target, err := project.BindTarget(p.bindDir)
		if err != nil {
			return nil, "", err
		}
		binding, err := catalog.BindingMutation(target, p.row.Slug, p.bindingsPath)
		if err != nil {
			return nil, "", err
		}
		mutations = append(mutations, binding)
	}
	return mutations, replacedExternal, nil
}

func (p *joinPlan) requireUnusedTarget() error {
	bindings, err := config.ProjectBindings()
	if err != nil {
		return err
	}
	for _, binding := range bindings {
		if config.SameName(binding.Store, p.row.Slug) {
			return fmt.Errorf("resolve the existing project binding to %q before adopting", binding.Store)
		}
	}
	rows, err := config.RemoteMemoryRows()
	if err != nil {
		return err
	}
	for _, row := range rows {
		if config.SameName(row.Slug, p.row.Slug) {
			return fmt.Errorf("store %q already exists, verify the existing join before continuing", row.Slug)
		}
		if p.token == "" || row.TokenFile == "" || row.TokenFile == "-" {
			continue
		}
		shared, err := referencesCredential(row.TokenFile, p.managedTokenFile)
		if err != nil {
			return fmt.Errorf("check credentials for %q: %w", row.Slug, err)
		}
		if shared {
			return fmt.Errorf("credentials for %q are in use by another store", p.row.Slug)
		}
	}
	return nil
}

func referencesCredential(path, managed string) (bool, error) {
	for range 40 {
		if path == managed {
			return true, nil
		}
		dir, name := filepath.Split(path)
		info, err := os.Lstat(path)
		switch {
		case os.IsNotExist(err):
			if !strings.EqualFold(name, filepath.Base(managed)) {
				return false, nil
			}
			if dir == "" {
				dir = "."
			}
			return sameFile(dir, filepath.Dir(managed))
		case err != nil:
			return false, err
		case info.Mode()&os.ModeSymlink == 0:
			return sameFile(path, managed)
		}
		next, err := os.Readlink(path)
		if err != nil {
			return false, err
		}
		if !filepath.IsAbs(next) {
			next = dir + next
		}
		path = next
	}
	return false, fmt.Errorf("too many credential symlinks")
}

func sameFile(a, b string) (bool, error) {
	first, err := os.Stat(a)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	second, err := os.Stat(b)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(first, second), nil
}

func (p *joinPlan) credentialMutation() (*statefile.Mutation, error) {
	if p.adopting {
		info, err := os.Lstat(p.managedTokenFile)
		switch {
		case err == nil:
			return nil, p.checkSavedCredential(info)
		case !os.IsNotExist(err):
			return nil, err
		case p.token == "":
			return nil, nil
		}
	}
	if p.token == "" {
		remove, err := statefile.Delete(p.managedTokenFile)
		return &remove, err
	}
	save, err := statefile.Put(p.managedTokenFile, []byte(p.token), 0o600)
	return &save, err
}

func (p *joinPlan) checkSavedCredential(info os.FileInfo) error {
	conflict := fmt.Errorf("credentials already exist for %q, resolve the conflict before adopting", p.row.Slug)
	if p.token == "" || info.Mode() != 0o600 || info.Size() != int64(len(p.token)) {
		return conflict
	}
	saved, err := os.ReadFile(p.managedTokenFile)
	if err != nil {
		return err
	}
	if string(saved) != p.token {
		return conflict
	}
	return nil
}

func (p *joinPlan) replacedExternalToken(existing config.MemoryRow, exists bool) (string, error) {
	if !exists || existing.TokenFile == "" || existing.TokenFile == "-" || existing.TokenFile == p.managedTokenFile {
		return "", nil
	}
	if p.token == "" {
		return "", fmt.Errorf("memory '%s' uses externally managed token file %q; refusing to remove its catalog reference during tokenless rejoin; resolve that credential explicitly first", p.row.Slug, existing.TokenFile)
	}
	return existing.TokenFile, nil
}
