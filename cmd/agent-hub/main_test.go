package main

import (
	"slices"
	"testing"
)

func TestAuthFromEnvFailsClosed(t *testing.T) {
	tests := []struct {
		name       string
		env        map[string]string
		wantLocked bool
		wantHeader string
		wantUsers  []string
	}{
		{"nothing set locks", nil, true, "", nil},
		{"header without users locks", map[string]string{"AUTH_HEADER": "X-Auth-Email"}, true, "X-Auth-Email", nil},
		{"users without header locks", map[string]string{"ALLOWED_USERS": "me@example.com"}, true, "", []string{"me@example.com"}},
		{"header and users", map[string]string{"AUTH_HEADER": " X-Auth-Email ", "ALLOWED_USERS": " a@example.com, ,b@example.com "},
			false, "X-Auth-Email", []string{"a@example.com", "b@example.com"}},
		{"explicitly open", map[string]string{"INSECURE_NO_AUTH": "true"}, false, "", nil},
		{"open needs exactly true", map[string]string{"INSECURE_NO_AUTH": "1"}, true, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := authFromEnv(func(k string) string { return tt.env[k] })
			if opts.Locked != tt.wantLocked || opts.AuthHeader != tt.wantHeader || !slices.Equal(opts.AllowedUsers, tt.wantUsers) {
				t.Errorf("authFromEnv = %+v", opts)
			}
		})
	}
}

func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"nope"}, {"controller", "extra"}} {
		if got := run(args); got != 2 {
			t.Errorf("run(%q) = %d, want 2", args, got)
		}
	}
}
