package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type configSource struct {
	path string
	auto bool
}

func resolveConfigPath(fs *flag.FlagSet, configFlag string) (configSource, bool, error) {
	explicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			explicit = true
		}
	})
	if explicit {
		if strings.TrimSpace(configFlag) == "" {
			return configSource{}, false, fmt.Errorf("--config must not be empty")
		}
		return configSource{path: configFlag, auto: false}, true, nil
	}
	if _, err := os.Stat(defaultConfigFile); err == nil {
		return configSource{path: defaultConfigFile, auto: true}, true, nil
	} else if errors.Is(err, os.ErrNotExist) {
		return configSource{}, false, nil
	} else {
		return configSource{}, false, fmt.Errorf("could not check config file %s: %w", defaultConfigFile, err)
	}
}

func loadConfigFile(path string) (map[string]json.RawMessage, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading config %s: %w", path, err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("reading config %s: %w", path, err)
	}
	return raw, nil
}

func applyConfig(fs *flag.FlagSet, src configSource, stderr io.Writer) error {
	raw, err := loadConfigFile(src.path)
	if err != nil {
		return err
	}

	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	allowed := map[string]*flag.Flag{}
	fs.VisitAll(func(f *flag.Flag) {
		if f.Name == "config" {
			return
		}
		allowed[f.Name] = f
	})

	for _, k := range keys {
		if isForbiddenConfigKey(k) {
			return fmt.Errorf("config key %q is not allowed: the secret key must come from %s, not the config file", k, secretKeyEnv)
		}
		if _, ok := allowed[k]; !ok {
			return fmt.Errorf("unknown config key %q in %s", k, src.path)
		}
	}

	if src.auto && !configQuiet(fs, raw, visited) {
		fmt.Fprintf(stderr, "Using config file %s\n", src.path)
	}

	if v, ok := raw["rpc-url"]; ok {
		if warn := rpcURLConfigWarning(v); warn != "" {
			fmt.Fprintln(stderr, warn)
		}
	}

	for _, k := range keys {
		if visited[k] {
			continue
		}
		v, err := configValueForFlag(allowed[k], raw[k])
		if err != nil {
			return fmt.Errorf("config key %q in %s: %w", k, src.path, err)
		}
		if sl, ok := allowed[k].Value.(*stringList); ok {
			for _, item := range v.list {
				if err := sl.Set(item); err != nil {
					return fmt.Errorf("config key %q in %s: %w", k, src.path, err)
				}
			}
			continue
		}
		if err := fs.Set(k, v.single); err != nil {
			return fmt.Errorf("config key %q in %s: %w", k, src.path, err)
		}
	}
	return nil
}

func isForbiddenConfigKey(k string) bool {
	switch strings.ToLower(strings.ReplaceAll(k, "_", "-")) {
	case "secret-key", "budget-gate-secret-key", "execute-secret-key":
		return true
	}
	return strings.EqualFold(k, secretKeyEnv)
}

type configValue struct {
	single string
	list   []string
}

func configValueForFlag(f *flag.Flag, raw json.RawMessage) (configValue, error) {
	switch f.Value.(type) {
	case *stringList:
		var items []string
		if err := json.Unmarshal(raw, &items); err == nil {
			for i, item := range items {
				if strings.TrimSpace(item) == "" {
					return configValue{}, fmt.Errorf("item %d must not be empty", i)
				}
			}
			return configValue{list: items}, nil
		}
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return configValue{list: []string{s}}, nil
		}
		return configValue{}, fmt.Errorf("must be a string or array of strings")
	}

	switch f.DefValue {
	case "true", "false":
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return configValue{}, fmt.Errorf("must be a boolean")
		}
		return configValue{single: strconv.FormatBool(b)}, nil
	}

	if isDurationFlag(f) {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return configValue{single: s}, nil
		}
		return configValue{}, fmt.Errorf("must be a duration string (for example \"90s\")")
	}
	if isIntFlag(f) {
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		var n json.Number
		// json.Number also accepts a quoted number; the config needs a JSON number.
		if err := dec.Decode(&n); err != nil || strings.HasPrefix(strings.TrimSpace(string(raw)), `"`) {
			return configValue{}, fmt.Errorf("must be an integer")
		}
		if strings.ContainsAny(n.String(), ".eE") {
			return configValue{}, fmt.Errorf("must be an integer")
		}
		if _, err := strconv.ParseInt(n.String(), 10, 64); err != nil {
			return configValue{}, fmt.Errorf("must be an integer")
		}
		return configValue{single: n.String()}, nil
	}
	if isFloatFlag(f) {
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.UseNumber()
		var n json.Number
		// json.Number also accepts a quoted number; the config needs a JSON number.
		if err := dec.Decode(&n); err != nil || strings.HasPrefix(strings.TrimSpace(string(raw)), `"`) {
			return configValue{}, fmt.Errorf("must be a number")
		}
		if _, err := strconv.ParseFloat(n.String(), 64); err != nil {
			return configValue{}, fmt.Errorf("must be a number")
		}
		return configValue{single: n.String()}, nil
	}

	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return configValue{}, fmt.Errorf("must be a string")
	}
	return configValue{single: s}, nil
}

// The flag package does not export its value types, so the kind of a flag is read from the
// flag.Getter value it holds.
func isDurationFlag(f *flag.Flag) bool {
	_, ok := flagValue(f).(time.Duration)
	return ok
}

func isIntFlag(f *flag.Flag) bool {
	switch flagValue(f).(type) {
	case int, int64:
		return true
	}
	return false
}

func isFloatFlag(f *flag.Flag) bool {
	_, ok := flagValue(f).(float64)
	return ok
}

func flagValue(f *flag.Flag) any {
	if g, ok := f.Value.(flag.Getter); ok {
		return g.Get()
	}
	return nil
}

func rpcURLConfigWarning(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if u.User != nil || u.RawQuery != "" || strings.Contains(lower, "apikey") || strings.Contains(lower, "api_key") || strings.Contains(lower, "token=") || strings.Contains(lower, "key=") {
		return fmt.Sprintf("Warning: rpc-url in the config file looks like it contains credentials (%s). Put the URL in %s instead and keep secrets out of the config file.", redactURL(s), rpcURLEnv)
	}
	return ""
}

// configQuiet reports whether --quiet is on, from the command line or else from the config file,
// before the file's values are applied.
func configQuiet(fs *flag.FlagSet, raw map[string]json.RawMessage, visited map[string]bool) bool {
	f := fs.Lookup("quiet")
	if f == nil {
		return false
	}
	if visited["quiet"] {
		return f.Value.String() == "true"
	}
	var quiet bool
	if v, ok := raw["quiet"]; ok && json.Unmarshal(v, &quiet) == nil {
		return quiet
	}
	return false
}
