package analysis

import (
	"archive/zip"
	"bytes"
	"os"
	"testing"
)

func archive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCheck(t *testing.T) {
	for _, tt := range []struct {
		name, filename string
		data           []byte
		want           bool
	}{
		{"single valid", "hello.go", []byte("package main\nfunc main() {}"), true},
		{"syntax error", "hello.go", []byte("package main\nfunc main( {"), false},
		{"missing entry", "hello.go", []byte("package homework\nfunc Solve() {}"), false},
		{"wrong entry signature", "hello.go", []byte("package main\nfunc main(n int) {}"), false},
		{"empty", "hello.go", nil, false},
		{"unsupported", "README.md", []byte("hello"), false},
		{"corrupted archive", "project.zip", []byte("bad zip"), false},
		{"archive valid", "project.zip", archive(t, map[string]string{"homework/go.mod": "module homework", "homework/main.go": "package main\nfunc main(){}"}), true},
		{"no module", "project.zip", archive(t, map[string]string{"main.go": "package main\nfunc main(){}"}), false},
		{"only README", "project.zip", archive(t, map[string]string{"README.md": "hello"}), false},
		{"tests only", "project.zip", archive(t, map[string]string{"go.mod": "module homework", "main_test.go": "package main\nfunc main(){}"}), false},
		{"different packages", "project.zip", archive(t, map[string]string{"go.mod": "module homework", "main.go": "package main\nfunc main(){}", "other.go": "package other"}), false},
		{"traversal", "project.zip", archive(t, map[string]string{"../main.go": "package main\nfunc main(){}"}), false},
		{"absolute path", "project.zip", archive(t, map[string]string{"/main.go": "package main"}), false},
		{"windows traversal", "project.zip", archive(t, map[string]string{"..\\main.go": "package main"}), false},
		{"multiple modules", "project.zip", archive(t, map[string]string{"go.mod": "module a", "sub/go.mod": "module b", "main.go": "package main\nfunc main(){}"}), false},
		{"different directories", "project.zip", archive(t, map[string]string{"go.mod": "module homework", "cmd/main.go": "package main\nfunc main(){}", "internal/lib.go": "package lib"}), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			checks := Check(tt.filename, tt.data)
			got := true
			for _, c := range checks {
				got = got && c.Passed
			}
			if got != tt.want {
				t.Fatalf("got %v, checks: %+v", got, checks)
			}
		})
	}
}

func TestArchiveLimits(t *testing.T) {
	_, err := readZIP(archive(t, map[string]string{"big.go": string(make([]byte, (2<<20)+1))}))
	if err == nil {
		t.Fatal("oversized inflated file accepted")
	}
	files := map[string]string{}
	for i := 0; i < 201; i++ {
		files[string(rune('а'+i))+".txt"] = "x"
	}
	if _, err := readZIP(archive(t, files)); err == nil {
		t.Fatal("too many entries accepted")
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: "link.go", Method: zip.Deflate}
	h.SetMode(os.ModeSymlink | 0777)
	w, _ := z.CreateHeader(h)
	w.Write([]byte("/etc/passwd"))
	z.Close()
	if _, err := readZIP(b.Bytes()); err == nil {
		t.Fatal("symlink accepted")
	}
}
