package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// writeConfig writes content to a config file in a fresh temp directory and
// returns its path.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeFile(t, path, content)
	return path
}

// readConfig returns the config file at path as written.
func readConfig(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// sampleConfig is the config file shape the README documents.
const sampleConfig = `current-context: dev
contexts:
  dev:
    server: http://dev:8080
    api-key: dev-key
  prod:
    server: https://prod.example.com
    api-key: prod-key
`

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// isolateEnv removes the WEAVECTL_* environment variables for the
// duration of the test so values from the developer's shell cannot
// leak into Load.
func isolateEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{EnvServer, EnvAPIKey} {
		if v, ok := os.LookupEnv(name); ok {
			t.Cleanup(func() { _ = os.Setenv(name, v) })
			_ = os.Unsetenv(name)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	isolateEnv(t)
	cfg, err := Load(Options{NoConfigFile: true})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server != DefaultServer || cfg.APIKey != "" {
		t.Fatalf("got %+v", cfg)
	}
}

func TestLoadEnvOverridesDefault(t *testing.T) {
	t.Setenv(EnvServer, "http://env:8080")
	t.Setenv(EnvAPIKey, "env-key")
	cfg, err := Load(Options{NoConfigFile: true})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server != "http://env:8080" || cfg.APIKey != "env-key" {
		t.Fatalf("got %+v", cfg)
	}
}

func TestLoadFlagOverridesEnv(t *testing.T) {
	t.Setenv(EnvServer, "http://env:8080")
	cfg, err := Load(Options{NoConfigFile: true, ServerFlag: "http://flag:9090", APIKeyFlag: "flag-key"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server != "http://flag:9090" || cfg.APIKey != "flag-key" {
		t.Fatalf("got %+v", cfg)
	}
}

func TestLoadConfigFileWithContext(t *testing.T) {
	isolateEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeFile(t, path, `current-context: prod
contexts:
  dev:
    server: http://dev:8080
    api-key: dev-key
  prod:
    server: https://prod.example.com
    api-key: prod-key
`)

	cfg, err := Load(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server != "https://prod.example.com" || cfg.APIKey != "prod-key" {
		t.Fatalf("current-context not applied: %+v", cfg)
	}

	cfg, err = Load(Options{ConfigPath: path, ContextFlag: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server != "http://dev:8080" || cfg.APIKey != "dev-key" {
		t.Fatalf("--context not applied: %+v", cfg)
	}

	if _, err := Load(Options{ConfigPath: path, ContextFlag: "nope"}); err == nil {
		t.Fatal("expected error for unknown context")
	}
}

func TestLoadConfigFileEnvAndFlagWin(t *testing.T) {
	isolateEnv(t) // clears a possible ambient WEAVECTL_SERVER; sets EnvAPIKey below
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeFile(t, path, `current-context: prod
contexts:
  prod:
    server: https://prod.example.com
    api-key: prod-key
`)
	t.Setenv(EnvAPIKey, "env-key")
	cfg, err := Load(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server != "https://prod.example.com" || cfg.APIKey != "env-key" {
		t.Fatalf("env should override file: %+v", cfg)
	}
}

// An explicit --config path that does not exist must be an error, not a
// silent fall back to the default server.
func TestLoadMissingExplicitConfigFileErrors(t *testing.T) {
	isolateEnv(t)
	path := filepath.Join(t.TempDir(), "absent.yaml")
	_, err := Load(Options{ConfigPath: path})
	if err == nil {
		t.Fatal("expected error for explicitly missing config file")
	}
	if !strings.Contains(err.Error(), "absent.yaml") {
		t.Fatalf("error should name the missing path: %v", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("error should wrap os.ErrNotExist: %v", err)
	}
}

// Without an explicit --config, a missing default config file is normal.
func TestLoadMissingDefaultConfigFileIsFine(t *testing.T) {
	isolateEnv(t)
	t.Setenv("HOME", t.TempDir()) // DefaultPath() finds no config here
	cfg, err := Load(Options{})
	if err != nil {
		t.Fatalf("missing default config file must not error: %v", err)
	}
	if cfg.Server != DefaultServer {
		t.Fatalf("got %+v", cfg)
	}
}

// ---- listing and switching contexts ----

func TestListContexts(t *testing.T) {
	isolateEnv(t)
	path := writeConfig(t, `current-context: prod
contexts:
  prod:
    server: https://prod.example.com
    api-key: prod-key
  dev:
    server: http://dev:8080
    api-key: dev-key
  bare: {}
`)
	opts := Options{ConfigPath: path}

	list, err := ListContexts(opts, "")
	if err != nil {
		t.Fatal(err)
	}
	// Sorted by name; an omitted server means the built-in default, and the
	// API key never appears.
	want := []ContextInfo{
		{Name: "bare", Server: DefaultServer},
		{Name: "dev", Server: "http://dev:8080"},
		{Name: "prod", Current: true, Server: "https://prod.example.com"},
	}
	if !slices.Equal(list, want) {
		t.Fatalf("got %+v\nwant %+v", list, want)
	}

	if list, err := ListContexts(opts, "dev"); err != nil || !slices.Equal(list, want[1:2]) {
		t.Fatalf("named lookup: got %+v, %v", list, err)
	}

	if _, err := ListContexts(opts, "nope"); err == nil || !strings.Contains(err.Error(), `context "nope" not found in `+path) {
		t.Fatalf("expected a not-found error naming the file, got %v", err)
	}

	// A default file that does not exist yet simply has no contexts.
	t.Setenv("HOME", t.TempDir())
	if list, err := ListContexts(Options{}, ""); err != nil || len(list) != 0 {
		t.Fatalf("missing default file: got %+v, %v", list, err)
	}

	if _, err := ListContexts(Options{ConfigPath: filepath.Join(t.TempDir(), "absent.yaml")}, ""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing explicit file should wrap os.ErrNotExist, got %v", err)
	}

	if _, err := ListContexts(Options{NoConfigFile: true}, ""); !errors.Is(err, errNoConfigFile) {
		t.Fatalf("--no-config should be refused, got %v", err)
	}
}

// A current-context that names no context must not stop the listing: it is
// exactly the state a user needs the listing to get out of.
func TestListContextsDanglingCurrent(t *testing.T) {
	path := writeConfig(t, `current-context: gone
contexts:
  dev:
    server: http://dev:8080
`)
	list, err := ListContexts(Options{ConfigPath: path}, "")
	if err != nil || len(list) != 1 || list[0].Current {
		t.Fatalf("got %+v, %v", list, err)
	}
}

func TestSetCurrentContext(t *testing.T) {
	isolateEnv(t)

	t.Run("only the current-context value changes", func(t *testing.T) {
		path := writeConfig(t, `# managed by hand
current-context: dev # the default
contexts:
  dev:
    server: http://dev:8080
    api-key: dev-key
  prod:
    server: https://prod.example.com
    api-key: prod-key # literal value
favorites: [dev, prod]
`)
		if err := SetCurrentContext(Options{ConfigPath: path}, "prod"); err != nil {
			t.Fatal(err)
		}
		want := `# managed by hand
current-context: prod # the default
contexts:
  dev:
    server: http://dev:8080
    api-key: dev-key
  prod:
    server: https://prod.example.com
    api-key: prod-key # literal value
favorites: [dev, prod]
`
		if got := readConfig(t, path); got != want {
			t.Fatalf("file after the switch:\n%s\nwant:\n%s", got, want)
		}
		cfg, err := Load(Options{ConfigPath: path})
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Server != "https://prod.example.com" || cfg.APIKey != "prod-key" {
			t.Fatalf("Load did not follow the new default: %+v", cfg)
		}
	})

	t.Run("the key is appended when missing", func(t *testing.T) {
		path := writeConfig(t, `contexts:
  dev:
    server: http://dev:8080
  prod:
    server: https://prod.example.com
`)
		if err := SetCurrentContext(Options{ConfigPath: path}, "prod"); err != nil {
			t.Fatal(err)
		}
		want := `contexts:
  dev:
    server: http://dev:8080
  prod:
    server: https://prod.example.com
current-context: prod
`
		if got := readConfig(t, path); got != want {
			t.Fatalf("file after the switch:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("an empty value is filled in", func(t *testing.T) {
		path := writeConfig(t, "current-context:\n"+strings.TrimPrefix(sampleConfig, "current-context: dev\n"))
		if err := SetCurrentContext(Options{ConfigPath: path}, "prod"); err != nil {
			t.Fatal(err)
		}
		if got := readConfig(t, path); got != strings.Replace(sampleConfig, "current-context: dev", "current-context: prod", 1) {
			t.Fatalf("file after the switch:\n%s", got)
		}
	})

	t.Run("an unknown context leaves the file alone", func(t *testing.T) {
		path := writeConfig(t, sampleConfig)
		err := SetCurrentContext(Options{ConfigPath: path}, "nope")
		if err == nil || !strings.Contains(err.Error(), `context "nope" not found in `+path) {
			t.Fatalf("expected a not-found error naming the file, got %v", err)
		}
		if got := readConfig(t, path); got != sampleConfig {
			t.Fatalf("the file changed:\n%s", got)
		}
	})

	t.Run("an already-current context does not rewrite the file", func(t *testing.T) {
		// The odd spacing would not survive a rewrite.
		path := writeConfig(t, "current-context:    dev\ncontexts:\n  dev:\n    server: http://dev:8080\n")
		past := time.Unix(1_000_000, 0)
		if err := os.Chtimes(path, past, past); err != nil {
			t.Fatal(err)
		}
		if err := SetCurrentContext(Options{ConfigPath: path}, "dev"); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(past) {
			t.Fatalf("the file was rewritten although dev is already current")
		}
	})

	t.Run("indentation is kept", func(t *testing.T) {
		path := writeConfig(t, "current-context: dev\ncontexts:\n    dev:\n        server: http://dev:8080\n    prod:\n        server: https://prod.example.com\n")
		if err := SetCurrentContext(Options{ConfigPath: path}, "prod"); err != nil {
			t.Fatal(err)
		}
		want := "current-context: prod\ncontexts:\n    dev:\n        server: http://dev:8080\n    prod:\n        server: https://prod.example.com\n"
		if got := readConfig(t, path); got != want {
			t.Fatalf("file after the switch:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("permissions are kept", func(t *testing.T) {
		for _, mode := range []os.FileMode{0o600, 0o644} {
			path := writeConfig(t, sampleConfig)
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			if err := SetCurrentContext(Options{ConfigPath: path}, "prod"); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != mode {
				t.Fatalf("mode changed: had %v, got %v", mode, info.Mode().Perm())
			}
		}
	})

	t.Run("no temp file is left behind", func(t *testing.T) {
		path := writeConfig(t, sampleConfig)
		if err := SetCurrentContext(Options{ConfigPath: path}, "prod"); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "config.yaml" {
			t.Fatalf("unexpected entries left behind: %v", entries)
		}
	})

	t.Run("a symlinked config is followed", func(t *testing.T) {
		real := writeConfig(t, sampleConfig)
		link := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.Symlink(real, link); err != nil {
			t.Skipf("symlinks are not supported here: %v", err)
		}
		if err := SetCurrentContext(Options{ConfigPath: link}, "prod"); err != nil {
			t.Fatal(err)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("the symlink was replaced: %v, %v", info, err)
		}
		if got := readConfig(t, real); !strings.HasPrefix(got, "current-context: prod\n") {
			t.Fatalf("the link target was not updated:\n%s", got)
		}
	})

	t.Run("a missing file is an error", func(t *testing.T) {
		err := SetCurrentContext(Options{ConfigPath: filepath.Join(t.TempDir(), "absent.yaml")}, "prod")
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected an os.ErrNotExist error, got %v", err)
		}
	})

	t.Run("a multi-document file is refused untouched", func(t *testing.T) {
		path := writeConfig(t, sampleConfig+"---\nextra: document\n")
		err := SetCurrentContext(Options{ConfigPath: path}, "prod")
		if err == nil || !strings.Contains(err.Error(), "multi-document") {
			t.Fatalf("expected a multi-document error, got %v", err)
		}
		if got := readConfig(t, path); got != sampleConfig+"---\nextra: document\n" {
			t.Fatalf("the file changed:\n%s", got)
		}
	})

	t.Run("a malformed file is rejected the way Load rejects it", func(t *testing.T) {
		path := writeConfig(t, "current-context: [not, a, string]\ncontexts:\n  prod:\n    server: http://prod.example.com\n")
		_, loadErr := Load(Options{ConfigPath: path})
		if loadErr == nil {
			t.Fatal("Load should reject the file too")
		}
		err := SetCurrentContext(Options{ConfigPath: path}, "prod")
		if err == nil || !strings.HasPrefix(err.Error(), "parse config ") {
			t.Fatalf("expected a parse error, got %v", err)
		}
	})

	t.Run("--no-config is refused", func(t *testing.T) {
		if err := SetCurrentContext(Options{NoConfigFile: true}, "prod"); !errors.Is(err, errNoConfigFile) {
			t.Fatalf("expected errNoConfigFile, got %v", err)
		}
	})
}
