package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kpo-3/internal/httpx"
	"kpo-3/internal/model"
	"kpo-3/internal/persistence"
)

type Service struct {
	dir  string
	repo *persistence.Repository[model.Artifact]
}

func New(dir string) (*Service, error) {
	repo, err := persistence.New[model.Artifact](filepath.Join(dir, "metadata"))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0700); err != nil {
		return nil, err
	}
	return &Service{dir, repo}, nil
}

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	httpx.Health(mux)
	mux.HandleFunc("POST /artifacts", s.upload)
	mux.HandleFunc("GET /artifacts/{id}", s.metadata)
	mux.HandleFunc("GET /artifacts/{id}/content", s.content)
	return mux
}

func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	filename := strings.TrimSpace(r.URL.Query().Get("filename"))
	if filename == "" || len(filename) > 255 || strings.ContainsAny(filename, "/\\\r\n\x00") {
		httpx.Error(w, 400, "invalid_filename", "Некорректное имя файла")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, model.MaxFileSize)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.Error(w, 413, "file_too_large", "Максимальный размер файла — 10 МиБ")
		} else {
			httpx.Error(w, 400, "invalid_file", "Не удалось прочитать файл")
		}
		return
	}
	hash := sha256.Sum256(data)
	a := model.Artifact{ID: persistence.NewID(), Filename: filename, Size: int64(len(data)), SHA256: hex.EncodeToString(hash[:]), CreatedAt: time.Now().UTC()}
	name := filepath.Join(s.dir, "files", a.ID)
	if err := persistence.AtomicWrite(name, data); err != nil {
		httpx.Error(w, 500, "storage_error", "Не удалось сохранить файл")
		return
	}
	if err := s.repo.Put(a.ID, a); err != nil {
		os.Remove(name)
		httpx.Error(w, 500, "storage_error", "Не удалось сохранить метаданные")
		return
	}
	httpx.JSON(w, 201, a)
}

func (s *Service) metadata(w http.ResponseWriter, r *http.Request) {
	a, err := s.repo.Get(r.PathValue("id"))
	if err != nil {
		s.readError(w, err)
		return
	}
	httpx.JSON(w, 200, a)
}

func (s *Service) content(w http.ResponseWriter, r *http.Request) {
	a, err := s.repo.Get(r.PathValue("id"))
	if err != nil {
		s.readError(w, err)
		return
	}
	f, err := os.Open(filepath.Join(s.dir, "files", a.ID))
	if err != nil {
		s.readError(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename}))
	http.ServeContent(w, r, a.Filename, a.CreatedAt, f)
}

func (s *Service) readError(w http.ResponseWriter, err error) {
	if errors.Is(err, os.ErrNotExist) {
		httpx.Error(w, 404, "artifact_not_found", "Артефакт не найден")
	} else {
		httpx.Error(w, 500, "storage_error", "Не удалось прочитать артефакт")
	}
}
