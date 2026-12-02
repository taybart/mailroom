package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// file is one config file as written, before includes are merged.
type file struct {
	Browser     string   `toml:"browser"`
	BrowserArgs []string `toml:"browser_args"`
	// Include lists other config files, relative to this one. Globs are
	// allowed and missing files are skipped, so public dotfiles can point
	// at a private file that only exists on some machines.
	Include []string `toml:"include"`
	Rules   []Rule   `toml:"rule"`
}

// Parse reads a config that has no file of its own; includes resolve
// against the working directory.
func Parse(data []byte) (*Config, error) {
	c, err := parse(data, "", nil)
	if err != nil {
		return nil, err
	}
	c.finish()
	return c, nil
}

func (c *Config) finish() {
	if c.Browser == "" {
		c.Browser = DefaultBrowser()
	}
}

// parse reads one file and merges its includes into it. Included files
// override the including file: their rules are checked first and any
// browser settings they make win. stack holds the files currently being
// parsed, to catch include cycles.
func parse(data []byte, path string, stack []string) (*Config, error) {
	prefix := ""
	if path != "" {
		prefix = Display(path) + ": "
	}
	var f file
	md, err := toml.Decode(string(data), &f)
	if err != nil {
		return nil, fmt.Errorf("%s%w", prefix, err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		return nil, fmt.Errorf("%sunknown config keys: %v", prefix, und)
	}
	warnings, err := compile(f.Rules)
	if err != nil {
		return nil, fmt.Errorf("%s%w", prefix, err)
	}

	c := &Config{Browser: f.Browser, BrowserArgs: f.BrowserArgs}
	for _, w := range warnings {
		c.Warnings = append(c.Warnings, prefix+w)
	}
	if path != "" {
		c.Files = []string{path}
	}
	stack = append(stack, path)
	var included []Rule
	for _, pattern := range f.Include {
		full, err := resolve(pattern, filepath.Dir(path))
		if err != nil {
			return nil, fmt.Errorf("%sinclude %q: %w", prefix, pattern, err)
		}
		// Glob returns a literal path only if it exists.
		paths, err := filepath.Glob(full)
		if err != nil {
			return nil, fmt.Errorf("%sinclude %q: %w", prefix, pattern, err)
		}
		if len(paths) == 0 {
			c.Missing = append(c.Missing, full)
		}
		for _, p := range paths {
			if slices.Contains(stack, p) {
				return nil, fmt.Errorf("%sinclude cycle through %s", prefix, Display(p))
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			inc, err := parse(data, p, stack)
			if err != nil {
				return nil, err
			}
			if inc.Browser != "" {
				c.Browser = inc.Browser
			}
			if inc.BrowserArgs != nil {
				c.BrowserArgs = inc.BrowserArgs
			}
			included = append(included, inc.Rules...)
			c.Files = append(c.Files, inc.Files...)
			c.Missing = append(c.Missing, inc.Missing...)
			c.Warnings = append(c.Warnings, inc.Warnings...)
		}
	}
	c.Rules = append(included, f.Rules...)
	return c, nil
}

// resolve turns an include pattern into an absolute one.
func resolve(pattern, dir string) (string, error) {
	if rest, ok := strings.CutPrefix(pattern, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		pattern = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(pattern) {
		pattern = filepath.Join(dir, pattern)
	}
	return pattern, nil
}

// display shortens paths inside the config dir for error messages.
func Display(p string) string {
	if rel, err := filepath.Rel(filepath.Dir(Path()), p); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return p
}
