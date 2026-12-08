// Package drawings is the pure logic of the drawing revision register: which
// revision of a customer drawing is the one the floor may work to, which
// controlled copies of it are out on the floor, and which jobs are bound to it.
//
// The package does no input or output. Every operation takes the register, the
// person doing it and the day it happened, validates everything before it
// touches a row, and appends one line to the history. A rejected operation
// leaves the register exactly as it was.
//
// The rules follow ISO 9001:2015 clause 7.5.3 (control of documented
// information): a document is approved before it is issued (7.5.2 c), the
// relevant version is available where it is needed and protected from improper
// use (7.5.3.1), and its distribution and changes are controlled (7.5.3.2). The
// older wording, ISO 9001:2008 4.2.3 g, said it outright: prevent the
// unintended use of obsolete documents. How this package does each of those is spelled out against
// the operation that does it.
package drawings

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Status is where one revision of a drawing stands.
type Status string

const (
	// Pending: received from the customer, not yet reviewed and released.
	// Nobody may issue it to the floor or cut metal to it.
	Pending Status = "pending"
	// Active: reviewed, approved and released. A drawing has at most one.
	Active Status = "active"
	// Obsolete: superseded by a later release, or withdrawn. Kept for the
	// record, never worked to.
	Obsolete Status = "obsolete"
)

// CopyStatus is where one controlled copy stands.
type CopyStatus string

const (
	Issued    CopyStatus = "issued"    // out on the floor
	Returned  CopyStatus = "returned"  // back in the document control office
	Destroyed CopyStatus = "destroyed" // destroyed, and somebody signed for it
)

// JobStatus is whether a job is still being made.
type JobStatus string

const (
	Open   JobStatus = "open"
	Closed JobStatus = "closed"
)

// FileRef points at an uploaded drawing file by its content hash. The bytes
// live beside the data file; the register keeps only the name, size and hash,
// and the hash is what proves a print matches the released revision.
type FileRef struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Revision is one revision of one drawing, as received from the customer.
type Revision struct {
	// Seq is the order revisions were entered in. It, not the label, decides
	// what supersedes what: customers letter, number and restart their
	// revisions in too many ways for a label to be sorted reliably.
	Seq            int      `json:"seq"`
	Rev            string   `json:"rev"`
	Status         Status   `json:"status"`
	ReceivedOn     string   `json:"receivedOn"`
	ReceivedVia    string   `json:"receivedVia,omitempty"`
	Change         string   `json:"change,omitempty"`
	File           *FileRef `json:"file,omitempty"`
	ApprovedBy     string   `json:"approvedBy,omitempty"`
	ReleasedOn     string   `json:"releasedOn,omitempty"`
	ObsoletedOn    string   `json:"obsoletedOn,omitempty"`
	ObsoleteReason string   `json:"obsoleteReason,omitempty"`
}

// Drawing is one customer drawing and every revision of it ever received.
type Drawing struct {
	ID         int        `json:"id"`
	Customer   string     `json:"customer"`
	Number     string     `json:"number"`
	Title      string     `json:"title,omitempty"`
	PartNumber string     `json:"partNumber,omitempty"`
	Revisions  []Revision `json:"revisions"`
}

// Copy is one controlled copy issued to the floor. Its number is printed on
// the copy, so whoever picks it up can look it up.
type Copy struct {
	No        int        `json:"no"`
	DrawingID int        `json:"drawingId"`
	Rev       string     `json:"rev"`
	IssuedTo  string     `json:"issuedTo"`
	IssuedBy  string     `json:"issuedBy"`
	IssuedOn  string     `json:"issuedOn"`
	Status    CopyStatus `json:"status"`
	ClosedOn  string     `json:"closedOn,omitempty"`
	ClosedBy  string     `json:"closedBy,omitempty"`
}

// Job is one production job, bound to the revision it is being made to.
type Job struct {
	Number    string    `json:"number"`
	DrawingID int       `json:"drawingId"`
	Rev       string    `json:"rev"`
	Qty       int       `json:"qty"`
	Status    JobStatus `json:"status"`
	OpenedOn  string    `json:"openedOn"`
	ClosedOn  string    `json:"closedOn,omitempty"`
}

// Event is one line of the history. The history is only ever appended to.
type Event struct {
	On        string `json:"on"`
	Kind      string `json:"kind"`
	Actor     string `json:"actor"`
	DrawingID int    `json:"drawingId,omitempty"`
	Rev       string `json:"rev,omitempty"`
	CopyNo    int    `json:"copyNo,omitempty"`
	Job       string `json:"job,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// Register is everything the tool knows.
type Register struct {
	Shop        string    `json:"shop"`
	Drawings    []Drawing `json:"drawings"`
	Copies      []Copy    `json:"copies"`
	Jobs        []Job     `json:"jobs"`
	Events      []Event   `json:"events"`
	NextDrawing int       `json:"nextDrawing"`
	NextCopy    int       `json:"nextCopy"`
}

// New is an empty register.
func New() *Register {
	r := &Register{}
	r.Normalise()
	return r
}

// Normalise fills in anything a hand-edited or older data file left out, so
// the rest of the package never has to guard against a nil slice or a counter
// that would hand out a number already used.
func (r *Register) Normalise() {
	if r.Drawings == nil {
		r.Drawings = []Drawing{}
	}
	if r.Copies == nil {
		r.Copies = []Copy{}
	}
	if r.Jobs == nil {
		r.Jobs = []Job{}
	}
	if r.Events == nil {
		r.Events = []Event{}
	}
	for i := range r.Drawings {
		if r.Drawings[i].Revisions == nil {
			r.Drawings[i].Revisions = []Revision{}
		}
		if r.Drawings[i].ID >= r.NextDrawing {
			r.NextDrawing = r.Drawings[i].ID + 1
		}
	}
	for _, c := range r.Copies {
		if c.No >= r.NextCopy {
			r.NextCopy = c.No + 1
		}
	}
	if r.NextDrawing < 1 {
		r.NextDrawing = 1
	}
	if r.NextCopy < 1 {
		r.NextCopy = 1
	}
}

// CopyLabel is how a copy number is printed on the copy.
func CopyLabel(no int) string { return fmt.Sprintf("CC-%04d", no) }

// ParseCopyLabel accepts "CC-0007", "cc7" or "7".
func ParseCopyLabel(s string) (int, error) {
	t := strings.TrimSpace(strings.ToUpper(s))
	if strings.HasPrefix(t, "CC") {
		t = strings.TrimPrefix(t[2:], "-")
	}
	n := 0
	if t == "" {
		return 0, fmt.Errorf("%q is not a copy number", s)
	}
	for _, ch := range t {
		if ch < '0' || ch > '9' || n > 1e8 {
			return 0, fmt.Errorf("%q is not a copy number", s)
		}
		n = n*10 + int(ch-'0')
	}
	if n == 0 {
		return 0, fmt.Errorf("%q is not a copy number", s)
	}
	return n, nil
}

// ---------- dates ----------

const dayLayout = "2006-01-02"

// Today is the local calendar day.
func Today() string { return time.Now().Format(dayLayout) }

// CheckDay refuses anything that is not a real YYYY-MM-DD date.
func CheckDay(s string) error {
	if _, err := time.Parse(dayLayout, s); err != nil {
		return fmt.Errorf("%q is not a date (YYYY-MM-DD)", s)
	}
	return nil
}

// DaysBetween counts whole days from a to b; negative if b is before a.
// Both must already have passed CheckDay.
func DaysBetween(a, b string) int {
	ta, errA := time.Parse(dayLayout, a)
	tb, errB := time.Parse(dayLayout, b)
	if errA != nil || errB != nil {
		return 0
	}
	return int(tb.Sub(ta).Hours() / 24)
}

// ---------- validation shared by every operation ----------

const maxText = 200

var errNoActor = errors.New("say who is doing this: every change to a controlled document is signed for")

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func checkText(field, s string, required bool) error {
	if required && s == "" {
		return fmt.Errorf("%s is required", field)
	}
	if len(s) > maxText {
		return fmt.Errorf("%s is longer than %d characters", field, maxText)
	}
	return nil
}

// stamp validates the person and the day every operation carries.
func stamp(by, on string) (string, string, error) {
	by, on = clean(by), strings.TrimSpace(on)
	if by == "" {
		return "", "", errNoActor
	}
	if err := checkText("the name", by, true); err != nil {
		return "", "", err
	}
	if err := CheckDay(on); err != nil {
		return "", "", err
	}
	return by, on, nil
}

func sameKey(a, b string) bool { return strings.EqualFold(clean(a), clean(b)) }
