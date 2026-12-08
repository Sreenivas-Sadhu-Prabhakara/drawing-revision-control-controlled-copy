package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sreenivas-sadhu-prabhakara/drawing-revision-control-controlled-copy/internal/drawings"
)

// maxBodyBytes caps every JSON request body. The interface never sends
// anything large; uploads have their own, larger cap.
const maxBodyBytes = 1 << 20 // 1 MiB

// Server wires the local web interface and the JSON API over one Store.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	// A page on some other site open in the same browser can still send a form
	// to the loopback address. Browsers name the sending origin on every
	// cross-origin write, so a write from anywhere but this page is refused.
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		if origin := r.Header.Get("Origin"); origin != "" {
			if u, err := url.Parse(origin); err != nil || u.Host != r.Host {
				writeError(w, http.StatusForbidden, errors.New("writes are accepted only from this tool's own page"))
				return
			}
		}
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/verify", s.handleVerify)
	s.mux.HandleFunc("GET /api/file", s.handleFile)
	s.mux.HandleFunc("GET /api/revisions.csv", s.csv("drawing-master-list.csv", drawings.WriteRevisionsCSV))
	s.mux.HandleFunc("GET /api/copies.csv", s.csv("controlled-copy-log.csv", drawings.WriteCopiesCSV))
	s.mux.HandleFunc("GET /api/jobs.csv", s.csv("job-revision-bindings.csv", drawings.WriteJobsCSV))
	s.mux.HandleFunc("GET /api/history.csv", s.csv("drawing-history.csv", drawings.WriteHistoryCSV))

	s.mux.HandleFunc("POST /api/drawing", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.AddDrawing(in.Customer, in.Number, in.Title, in.PartNumber, in.By, in.On)
	}))
	s.mux.HandleFunc("PUT /api/drawing", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.EditDrawing(in.DrawingID, in.Title, in.PartNumber, in.By, in.On)
	}))
	s.mux.HandleFunc("POST /api/revision", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.AddRevision(in.DrawingID, in.Rev, in.ReceivedOn, in.ReceivedVia, in.Change, in.By, in.On)
	}))
	s.mux.HandleFunc("POST /api/release", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.Release(in.DrawingID, in.Rev, in.By, in.On)
	}))
	s.mux.HandleFunc("POST /api/withdraw", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.Withdraw(in.DrawingID, in.Reason, in.By, in.On)
	}))
	s.mux.HandleFunc("POST /api/copy", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.IssueCopy(in.DrawingID, in.IssuedTo, in.By, in.On)
	}))
	s.mux.HandleFunc("POST /api/copy/close", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.CloseCopy(in.No, drawings.CopyStatus(in.Status), in.By, in.On)
	}))
	s.mux.HandleFunc("POST /api/job", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.OpenJob(in.Job, in.DrawingID, in.Qty, in.By, in.On)
	}))
	s.mux.HandleFunc("POST /api/job/rebind", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.RebindJob(in.Job, in.By, in.On)
	}))
	s.mux.HandleFunc("POST /api/job/close", s.write(func(r *drawings.Register, in request) (any, error) {
		return r.CloseJob(in.Job, in.By, in.On)
	}))
	s.mux.HandleFunc("PUT /api/settings", s.write(func(r *drawings.Register, in request) (any, error) {
		shop := strings.TrimSpace(in.Shop)
		if len(shop) > 200 {
			return nil, errors.New("the shop name is longer than 200 characters")
		}
		r.Shop = shop
		return map[string]string{"shop": shop}, nil
	}))
	s.mux.HandleFunc("POST /api/revision/file", s.handleUpload)
}

// request is every field any write takes. One shape keeps the interface and
// the tests simple; each operation reads the fields it needs and the domain
// validates them.
type request struct {
	By          string `json:"by"`
	On          string `json:"on"`
	DrawingID   int    `json:"drawingId"`
	Customer    string `json:"customer"`
	Number      string `json:"number"`
	Title       string `json:"title"`
	PartNumber  string `json:"partNumber"`
	Rev         string `json:"rev"`
	ReceivedOn  string `json:"receivedOn"`
	ReceivedVia string `json:"receivedVia"`
	Change      string `json:"change"`
	Reason      string `json:"reason"`
	IssuedTo    string `json:"issuedTo"`
	No          int    `json:"no"`
	Status      string `json:"status"`
	Job         string `json:"job"`
	Qty         int    `json:"qty"`
	Shop        string `json:"shop"`
}

// write decodes a request, runs op under the store's write lock, saves, and
// returns op's result. A blank date means today.
func (s *Server) write(op func(*drawings.Register, request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in request
		if err := decodeBody(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(in.On) == "" {
			in.On = drawings.Today()
		}
		var out any
		if err := s.store.Write(func(reg *drawings.Register) error {
			var err error
			out, err = op(reg, in)
			return err
		}); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
}

// ---------- reads ----------

type stateResponse struct {
	Today    string             `json:"today"`
	DataFile string             `json:"dataFile"`
	FilesDir string             `json:"filesDir"`
	Shop     string             `json:"shop"`
	Drawings []drawings.Drawing `json:"drawings"`
	Copies   []drawings.Copy    `json:"copies"`
	Jobs     []drawings.Job     `json:"jobs"`
	Events   []drawings.Event   `json:"events"`
	Findings []drawings.Finding `json:"findings"`
	Summary  drawings.Summary   `json:"summary"`
	AsOf     string             `json:"asOf"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	asOf := strings.TrimSpace(r.URL.Query().Get("asOf"))
	if asOf == "" {
		asOf = drawings.Today()
	}
	if err := drawings.CheckDay(asOf); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := stateResponse{Today: drawings.Today(), AsOf: asOf, DataFile: s.store.Path(), FilesDir: s.store.FilesDir()}
	// The JSON is encoded under the read lock: the slices share backing arrays
	// with the register.
	s.store.Read(func(reg *drawings.Register) {
		out.Shop = reg.Shop
		out.Drawings, out.Copies, out.Jobs, out.Events = reg.Drawings, reg.Copies, reg.Jobs, reg.Events
		out.Findings, out.Summary = reg.Exposure(asOf)
		writeJSON(w, http.StatusOK, out)
	})
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var out drawings.Check
	if raw := strings.TrimSpace(q.Get("copy")); raw != "" {
		no, err := drawings.ParseCopyLabel(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		s.store.Read(func(reg *drawings.Register) { out = reg.VerifyCopy(no) })
	} else {
		s.store.Read(func(reg *drawings.Register) { out = reg.Verify(q.Get("customer"), q.Get("number"), q.Get("rev")) })
	}
	writeJSON(w, http.StatusOK, out)
}

// handleFile serves an uploaded drawing. It is always sent as a download, never
// rendered in the page: the file came from outside and is not trusted.
func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	sha := r.URL.Query().Get("sha")
	name := ""
	s.store.Read(func(reg *drawings.Register) {
		for _, d := range reg.Drawings {
			for _, rv := range d.Revisions {
				if rv.File != nil && rv.File.SHA256 == sha {
					name = fmt.Sprintf("%s_%s_rev-%s%s", d.Customer, d.Number, rv.Rev, filepath.Ext(rv.File.Name))
				}
			}
		}
	})
	if name == "" {
		writeError(w, http.StatusNotFound, errors.New("no revision on the register has that file"))
		return
	}
	f, err := s.store.OpenFile(sha)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("the file is missing from %s", s.store.FilesDir()))
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	_, _ = io.Copy(w, f)
}

func (s *Server) csv(filename string, fn func(io.Writer, *drawings.Register) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		// An export does not touch the data file, so a write that fails
		// part-way loses nothing: download it again.
		s.store.Read(func(reg *drawings.Register) { _ = fn(w, reg) })
	}
}

// ---------- upload ----------

// handleUpload stores a drawing file and attaches it to a pending revision.
// The revision is checked before any bytes are stored, and a file that ends up
// unattached is removed again.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, err := strconv.Atoi(q.Get("drawingId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a drawing id", q.Get("drawingId")))
		return
	}
	rev, by, on := q.Get("rev"), q.Get("by"), strings.TrimSpace(q.Get("on"))
	if on == "" {
		on = drawings.Today()
	}
	var refuse error
	s.store.Read(func(reg *drawings.Register) { refuse = reg.CanAttach(id, rev) })
	if refuse != nil {
		writeError(w, http.StatusBadRequest, refuse)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxFileBytes+1<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("send the drawing as a form upload: %w", err))
		return
	}
	var part io.Reader
	var name string
	for {
		p, err := reader.NextPart()
		if err != nil {
			writeError(w, http.StatusBadRequest, errors.New("the upload has no file in it"))
			return
		}
		if p.FormName() == "file" && p.FileName() != "" {
			part, name = p, p.FileName()
			break
		}
	}
	ref, err := s.store.SaveFile(name, part)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	err = s.store.Write(func(reg *drawings.Register) error {
		replaced := ""
		if d, err := reg.Drawing(id); err == nil {
			if rv, err := d.Revision(rev); err == nil && rv.File != nil {
				replaced = rv.File.SHA256
			}
		}
		err := reg.AttachFile(id, rev, ref, by, on)
		// Drop whatever nothing refers to any more: the upload if it was
		// refused, or the file it replaced.
		for _, sha := range []string{ref.SHA256, replaced} {
			if sha != "" && !reg.FileReferenced(sha) {
				s.store.RemoveFile(sha)
			}
		}
		return err
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, ref)
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
