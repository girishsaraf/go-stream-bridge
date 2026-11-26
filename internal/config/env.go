package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
)

// ExpandEnv replaces ${NAME} references with environment values before JSON
// parsing. Values are JSON-escaped, so quotes and backslashes in secrets are
// safe. $$ produces a literal $. A reference to an unset variable is an error
// so deployments fail fast instead of starting with an empty credential.
func ExpandEnv(data []byte) ([]byte, error) {
	var out bytes.Buffer
	out.Grow(len(data))

	for i := 0; i < len(data); {
		if data[i] != '$' {
			out.WriteByte(data[i])
			i++
			continue
		}

		if i+1 < len(data) && data[i+1] == '$' {
			out.WriteByte('$')
			i += 2
			continue
		}

		if i+1 >= len(data) || data[i+1] != '{' {
			out.WriteByte('$')
			i++
			continue
		}

		end := bytes.IndexByte(data[i+2:], '}')
		if end < 0 {
			return nil, fmt.Errorf("unterminated environment variable reference at byte %d", i)
		}

		name := string(data[i+2 : i+2+end])
		if !validEnvName(name) {
			return nil, fmt.Errorf("invalid environment variable name %q", name)
		}

		value, ok := os.LookupEnv(name)
		if !ok {
			return nil, fmt.Errorf("environment variable %q is not set", name)
		}

		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode environment variable %q: %w", name, err)
		}
		out.Write(encoded[1 : len(encoded)-1])

		i += 2 + end + 1
	}

	return out.Bytes(), nil
}

func validEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r == '_':
		case r >= 'A' && r <= 'Z':
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
