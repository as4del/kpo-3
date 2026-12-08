package analysis

import (
	"archive/zip"
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path"
	"sort"
	"strings"

	"kpo-3/internal/model"
)

// Check never extracts archives or executes uploaded code.
func Check(filename string, data []byte) []model.Check {
	checks := []model.Check{{Name: "non_empty", Passed: len(data) > 0, Details: fmt.Sprintf("Размер: %d байт", len(data))}}
	if len(data) == 0 {
		return checks
	}
	files := map[string][]byte{}
	ext := strings.ToLower(path.Ext(filename))
	switch ext {
	case ".go":
		files[filename] = data
	case ".zip":
		var err error
		files, err = readZIP(data)
		checks = append(checks, model.Check{Name: "archive", Passed: err == nil, Details: "ZIP прочитан в памяти; пути и лимиты проверены"})
		if err != nil {
			checks[len(checks)-1].Details = err.Error()
			return checks
		}
		mods := []string{}
		for name := range files {
			if path.Base(name) == "go.mod" {
				mods = append(mods, name)
			}
		}
		validMod := len(mods) == 1
		if validMod {
			validMod = false
			for _, line := range strings.Split(string(files[mods[0]]), "\n") {
				fields := strings.Fields(line)
				if len(fields) >= 2 && fields[0] == "module" && fields[1] != "//" {
					validMod = true
				}
			}
		}
		checks = append(checks, model.Check{Name: "go_module", Passed: validMod, Details: "Ожидается один go.mod с директивой module (допустима общая папка в архиве)"})
		if validMod {
			root := path.Dir(mods[0])
			if root != "." {
				for name := range files {
					if !strings.HasPrefix(name, root+"/") {
						delete(files, name)
					}
				}
			}
		}
	default:
		return append(checks, model.Check{Name: "format", Passed: false, Details: "Поддерживаются отдельный .go файл или ZIP Go-проекта"})
	}
	names := []string{}
	for name := range files {
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	checks = append(checks, model.Check{Name: "sources", Passed: len(names) > 0, Details: fmt.Sprintf("Найдено Go-файлов (без тестов): %d", len(names))})
	if len(names) == 0 {
		return checks
	}
	syntaxOK, packagesOK, entry := true, true, false
	details := []string{}
	packages := map[string]string{}
	for _, name := range names {
		f, err := parser.ParseFile(token.NewFileSet(), name, files[name], parser.AllErrors)
		if err != nil {
			syntaxOK = false
			details = append(details, err.Error())
			continue
		}
		dir := path.Dir(name)
		if old, ok := packages[dir]; ok && old != f.Name.Name {
			packagesOK = false
		}
		packages[dir] = f.Name.Name
		if f.Name.Name == "main" {
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if ok && fn.Name.Name == "main" && fn.Recv == nil && fn.Type.Params.NumFields() == 0 && fn.Type.Results.NumFields() == 0 && fn.Type.TypeParams.NumFields() == 0 {
					entry = true
				}
			}
		}
	}
	syntaxDetails := "Синтаксис Go-файлов корректен"
	if !syntaxOK {
		syntaxDetails = strings.Join(details, "; ")
		if len(syntaxDetails) > 4000 {
			syntaxDetails = syntaxDetails[:4000]
		}
	}
	return append(checks,
		model.Check{Name: "syntax", Passed: syntaxOK, Details: syntaxDetails},
		model.Check{Name: "packages", Passed: packagesOK, Details: "В каждом каталоге должен быть один пакет"},
		model.Check{Name: "entrypoint", Passed: entry, Details: "Требуется package main с func main() без параметров и результата"})
}

func readZIP(data []byte) (map[string][]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("повреждённый ZIP: %v", err)
	}
	if len(z.File) > 200 {
		return nil, fmt.Errorf("в ZIP больше 200 записей")
	}
	files := map[string][]byte{}
	seen := map[string]bool{}
	var total uint64
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "" || strings.ContainsAny(name, "\\\x00") || strings.Contains(name, ":") || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
			return nil, fmt.Errorf("недопустимый путь ZIP: %q", f.Name)
		}
		if seen[name] {
			return nil, fmt.Errorf("повтор пути ZIP: %s", name)
		}
		seen[name] = true
		if !f.Mode().IsRegular() && !f.FileInfo().IsDir() {
			return nil, fmt.Errorf("разрешены только обычные файлы и каталоги")
		}
		if f.FileInfo().IsDir() {
			continue
		}
		total += f.UncompressedSize64
		if f.UncompressedSize64 > 2<<20 || total > 20<<20 {
			return nil, fmt.Errorf("лимит распаковки: 2 МиБ на файл, 20 МиБ суммарно")
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r, (2<<20)+1))
		r.Close()
		if err != nil {
			return nil, err
		}
		if len(b) > 2<<20 {
			return nil, fmt.Errorf("слишком большой файл ZIP")
		}
		ignored := false
		for _, part := range strings.Split(name, "/") {
			if part == "vendor" || part == ".git" || part == "__MACOSX" {
				ignored = true
			}
		}
		if !ignored {
			files[name] = b
		}
	}
	return files, nil
}
