package web

import (
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/shuricksumy/trapdoor/internal/backup"
	"github.com/shuricksumy/trapdoor/internal/httpx"
)

// Checking a backup without restoring it: the file is read to its end (which
// verifies all of it), and the answer says what is inside. Nothing is stored.

func (s *Server) registerBackupCheckRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/backups/check", s.handleCheckUpload)
	mux.HandleFunc("POST /api/v1/backups/files/{name}/check", s.handleCheckFile)
}

// sourceReader keeps the first real error of reading the file itself, which
// would otherwise look like a damaged backup.
type sourceReader struct {
	r   io.Reader
	err error
}

func (s *sourceReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) && s.err == nil {
		s.err = err
	}
	return n, err
}

func writeCheck(w http.ResponseWriter, file io.Reader, passphrase string) {
	src := &sourceReader{r: file}
	rep, err := backup.Check(src, passphrase)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(src.err, &tooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "the file is larger than 2 GB")
	case src.err != nil:
		httpx.WriteError(w, http.StatusBadRequest, "the file could not be read to its end: "+src.err.Error())
	case err != nil:
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
	default:
		httpx.WriteJSON(w, http.StatusOK, rep)
	}
}

// handleCheckUpload checks an uploaded file (multipart: passphrase, then file).
func (s *Server) handleCheckUpload(w http.ResponseWriter, r *http.Request) {
	fields, file, ok := backupForm(w, r)
	if ok {
		writeCheck(w, file, fields["passphrase"])
	}
}

// handleCheckFile checks a file of the backup folder, with the passphrase of
// scheduled backups unless another is given (it may have been changed since).
func (s *Server) handleCheckFile(w http.ResponseWriter, r *http.Request) {
	path, ok := s.backupPath(w, r)
	if !ok {
		return
	}
	var req BackupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Passphrase == "" {
		req.Passphrase = s.BackupPassphrase
	}
	f, err := os.Open(path)
	if err != nil {
		httpx.WriteError(w, http.StatusNotFound, "no such backup")
		return
	}
	defer func() { _ = f.Close() }()
	writeCheck(w, f, req.Passphrase)
}
