package main

import "testing"

func TestProtectedLocalPaths(t *testing.T) {
	for _, path := range []string{`C:\`, `C:\Windows`, `C:\Windows\System32`, `C:\Program Files\app`, `C:\ProgramData`} {
		if !protectedLocalPath(path) {
			t.Fatalf("%s should be protected", path)
		}
	}
	if protectedLocalPath(`C:\Users\china\Documents\experiment`) {
		t.Fatal("ordinary project path should not be protected")
	}
	for _, name := range []string{"", ".", "..", `a\b`, "a/b"} {
		if validBaseName(name) == nil {
			t.Fatalf("invalid name accepted: %q", name)
		}
	}
}
