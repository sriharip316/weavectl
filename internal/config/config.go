// Package config resolves the connection settings for a weavectl
// invocation. Precedence, highest first:
//
//  1. --server / --api-key / --context flags
//  2. WEAVECTL_SERVER / WEAVECTL_API_KEY environment variables
//  3. the context named by current-context in the config file
//  4. built-in default (http://localhost:8080)
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	EnvServer = "WEAVECTL_SERVER"
	EnvAPIKey = "WEAVECTL_API_KEY"

	DefaultServer = "http://localhost:8080"
)

// Context is a named set of connection settings in the config file.
type Context struct {
	Server string `yaml:"server"`
	APIKey string `yaml:"api-key,omitempty"`
}

// File is the on-disk representation of ~/.weavectl/config.yaml.
type File struct {
	CurrentContext string             `yaml:"current-context"`
	Contexts       map[string]Context `yaml:"contexts"`
}

// ContextInfo is one context as listed by ListContexts. The API key is
// deliberately absent: listings end up in terminals, logs and bug reports.
type ContextInfo struct {
	Name    string `json:"name"`
	Current bool   `json:"current"`
	Server  string `json:"server"`
}

// Config is the resolved configuration for one invocation.
type Config struct {
	Server string
	APIKey string
}

// Options carries the command-line overrides.
type Options struct {
	ServerFlag   string
	APIKeyFlag   string
	ContextFlag  string
	ConfigPath   string
	WarnOut      io.Writer // receives warnings (e.g. unreadable config file); defaults to discarding
	NoConfigFile bool      // --config ignored entirely (tests)
}

// errNoConfigFile is returned by the commands that read or change the
// config file when --no-config opts out of it.
var errNoConfigFile = errors.New("the config file is disabled by --no-config")

// DefaultPath returns ~/.weavectl/config.yaml.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".weavectl", "config.yaml"), nil
}

// Path returns the config file opts selects: --config when set, otherwise
// the default location.
func Path(opts Options) (string, error) {
	if opts.ConfigPath != "" {
		return opts.ConfigPath, nil
	}
	return DefaultPath()
}

// Load resolves the effective configuration.
func Load(opts Options) (*Config, error) {
	cfg := &Config{Server: DefaultServer}

	if opts.NoConfigFile {
		applyOverrides(cfg, opts)
		return cfg, nil
	}

	f, path, err := readFile(opts)
	if err != nil {
		return nil, err
	}

	if f != nil {
		name := f.CurrentContext
		if opts.ContextFlag != "" {
			name = opts.ContextFlag
		}
		if name != "" {
			ctx, ok := f.Contexts[name]
			if !ok {
				return nil, fmt.Errorf("context %q not found in %s", name, path)
			}
			if ctx.Server != "" {
				cfg.Server = ctx.Server
			}
			cfg.APIKey = ctx.APIKey
		}
	}

	applyOverrides(cfg, opts)
	return cfg, nil
}

// readFile loads the config file opts selects and returns it with its path.
// A missing default file is fine and yields a nil File; an explicitly
// requested --config path that does not exist is an error.
func readFile(opts Options) (*File, string, error) {
	path, err := Path(opts)
	if err != nil {
		return nil, "", fmt.Errorf("determine config path: %w", err)
	}
	f, err := loadFile(path)
	switch {
	case err == nil:
	case opts.ConfigPath == "" && errors.Is(err, os.ErrNotExist):
	default:
		return nil, "", err
	}
	return f, path, nil
}

// ListContexts returns the contexts in the config file opts selects, sorted
// by name; Current marks the context current-context names and Server is
// what the context connects to. A non-empty name narrows the result to that
// context and must exist. A missing default file simply has no contexts.
func ListContexts(opts Options, name string) ([]ContextInfo, error) {
	if opts.NoConfigFile {
		return nil, errNoConfigFile
	}
	f, path, err := readFile(opts)
	if err != nil {
		return nil, err
	}
	if f == nil {
		f = &File{}
	}
	var list []ContextInfo
	for _, n := range slices.Sorted(maps.Keys(f.Contexts)) {
		if name != "" && n != name {
			continue
		}
		server := f.Contexts[n].Server
		if server == "" {
			server = DefaultServer // the fallback Load applies too
		}
		list = append(list, ContextInfo{Name: n, Current: n == f.CurrentContext, Server: server})
	}
	if name != "" && len(list) == 0 {
		return nil, fmt.Errorf("context %q not found in %s", name, path)
	}
	return list, nil
}

func applyOverrides(cfg *Config, opts Options) {
	if v := os.Getenv(EnvServer); v != "" {
		cfg.Server = v
	}
	if v := os.Getenv(EnvAPIKey); v != "" {
		cfg.APIKey = v
	}
	// Flags win over everything.
	if opts.ServerFlag != "" {
		cfg.Server = opts.ServerFlag
	}
	if opts.APIKeyFlag != "" {
		cfg.APIKey = opts.APIKeyFlag
	}
}

func loadFile(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	return parseFile(path, data)
}

func parseFile(path string, data []byte) (*File, error) {
	var f File
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	return &f, nil
}

// ---- changing the config file ----

// SetCurrentContext points current-context at name in the config file opts
// selects, so later invocations default to that context. The context must
// already exist: contexts are created by editing the file. Nothing else in
// the file changes, and an already-current context leaves it untouched.
func SetCurrentContext(opts Options, name string) error {
	if opts.NoConfigFile {
		return errNoConfigFile
	}
	path, err := Path(opts)
	if err != nil {
		return fmt.Errorf("determine config path: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config %s: %w", path, err)
	}
	// The same parse Load runs, so a malformed file fails the same way.
	f, err := parseFile(path, data)
	if err != nil {
		return err
	}
	if _, ok := f.Contexts[name]; !ok {
		return fmt.Errorf("context %q not found in %s", name, path)
	}
	if f.CurrentContext == name {
		return nil
	}

	// Edit the document tree instead of re-marshaling File: comments, key
	// order and unrecognized fields all survive, and only the one value
	// changes.
	var doc, extra yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("parse config %s: %w", path, err)
	}
	err = dec.Decode(&extra)
	switch {
	case errors.Is(err, io.EOF):
	case err != nil:
		return fmt.Errorf("parse config %s: %w", path, err)
	default:
		// Re-encoding writes the first document only.
		return fmt.Errorf("write config %s: multi-document config files are not supported", path)
	}
	if err := setCurrentContext(&doc, name); err != nil {
		return fmt.Errorf("set current-context in %s: %w", path, err)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(indentOf(data))
	if err := enc.Encode(&doc); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return replaceFile(path, buf.Bytes())
}

// setCurrentContext points the document's current-context value at name,
// adding the key when the document does not have it.
func setCurrentContext(doc *yaml.Node, name string) error {
	root := doc
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return errors.New("empty document")
		}
		root = root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return errors.New("config is not a mapping")
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "current-context" {
			continue
		}
		v := root.Content[i+1]
		if v.Kind != yaml.ScalarNode {
			// Editing an alias in place would change every use of its anchor.
			return errors.New("current-context is an alias")
		}
		v.Tag, v.Value = "!!str", name
		v.Style &^= yaml.LiteralStyle | yaml.FoldedStyle // a block scalar would add a newline
		return nil
	}
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "current-context"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name},
	)
	return nil
}

// indentOf returns the indentation width of data, or 2 when it has none, so
// a rewritten file keeps the indentation it was written with.
func indentOf(data []byte) int {
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, " ") && strings.TrimSpace(line) != "" {
			return len(line) - len(strings.TrimLeft(line, " "))
		}
	}
	return 2
}

// replaceFile atomically replaces the config file at path with data: the
// content goes to a private temp file in the same directory, which is then
// renamed over the target, so an interrupted write cannot leave a truncated
// config behind. An existing file keeps its permissions, and a symlink is
// followed so the link survives.
func replaceFile(path string, data []byte) error {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".config.yaml-*")
	if err != nil {
		return writeError(path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // a no-op once renamed

	if err := tmp.Chmod(mode); err != nil {
		return writeError(path, err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return writeError(path, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return writeError(path, err)
	}
	if err := tmp.Close(); err != nil {
		return writeError(path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return writeError(path, err)
	}
	return nil
}

func writeError(path string, err error) error {
	return fmt.Errorf("write config %s: %w", path, err)
}
