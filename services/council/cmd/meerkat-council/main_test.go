package main

import "testing"

func TestResolveAuthDir(t *testing.T) {
	t.Run("fallback when unset", func(t *testing.T) {
		t.Setenv("MEERKAT_AUTH_DIR", "")
		if got := resolveAuthDir("/fallback/omp"); got != "/fallback/omp" {
			t.Fatalf("resolveAuthDir = %q, want %q", got, "/fallback/omp")
		}
	})

	t.Run("fallback when whitespace", func(t *testing.T) {
		t.Setenv("MEERKAT_AUTH_DIR", "  \t\n ")
		if got := resolveAuthDir("/fallback/omp"); got != "/fallback/omp" {
			t.Fatalf("resolveAuthDir = %q, want %q", got, "/fallback/omp")
		}
	})

	t.Run("uses trimmed env var", func(t *testing.T) {
		t.Setenv("MEERKAT_AUTH_DIR", " /var/lib/meerkat-auth ")
		if got := resolveAuthDir("/fallback/omp"); got != "/var/lib/meerkat-auth" {
			t.Fatalf("resolveAuthDir = %q, want %q", got, "/var/lib/meerkat-auth")
		}
	})
}
