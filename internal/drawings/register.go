package drawings

import (
	"fmt"
	"strings"
)

// ---------- lookups ----------

// Drawing finds a drawing by id. The pointer is into the register.
func (r *Register) Drawing(id int) (*Drawing, error) {
	for i := range r.Drawings {
		if r.Drawings[i].ID == id {
			return &r.Drawings[i], nil
		}
	}
	return nil, fmt.Errorf("no drawing %d on the register", id)
}

// Find looks a drawing up by its customer and number. An empty customer matches
// any customer; more than one match comes back as all of them.
func (r *Register) Find(customer, number string) []*Drawing {
	var out []*Drawing
	for i := range r.Drawings {
		d := &r.Drawings[i]
		if sameKey(d.Number, number) && (clean(customer) == "" || sameKey(d.Customer, customer)) {
			out = append(out, d)
		}
	}
	return out
}

// Active is the released revision, or nil if there is none.
func (d *Drawing) Active() *Revision {
	for i := range d.Revisions {
		if d.Revisions[i].Status == Active {
			return &d.Revisions[i]
		}
	}
	return nil
}

// Revision finds a revision by its label.
func (d *Drawing) Revision(rev string) (*Revision, error) {
	for i := range d.Revisions {
		if sameKey(d.Revisions[i].Rev, rev) {
			return &d.Revisions[i], nil
		}
	}
	return nil, fmt.Errorf("drawing %s has no revision %q", d.Number, clean(rev))
}

// NewerPending lists pending revisions entered after the active one (or all
// pending revisions when nothing is active): the customer has sent a change
// that nobody has reviewed yet.
func (d *Drawing) NewerPending() []Revision {
	floor := 0
	if a := d.Active(); a != nil {
		floor = a.Seq
	}
	var out []Revision
	for _, rv := range d.Revisions {
		if rv.Status == Pending && rv.Seq > floor {
			out = append(out, rv)
		}
	}
	return out
}

// Job finds a job by its number.
func (r *Register) Job(number string) (*Job, error) {
	for i := range r.Jobs {
		if sameKey(r.Jobs[i].Number, number) {
			return &r.Jobs[i], nil
		}
	}
	return nil, fmt.Errorf("no job %q on the register", clean(number))
}

// Copy finds a controlled copy by its number.
func (r *Register) Copy(no int) (*Copy, error) {
	for i := range r.Copies {
		if r.Copies[i].No == no {
			return &r.Copies[i], nil
		}
	}
	return nil, fmt.Errorf("no controlled copy %s on the register", CopyLabel(no))
}

// FileReferenced reports whether any revision points at the file with this hash.
func (r *Register) FileReferenced(sha string) bool {
	for _, d := range r.Drawings {
		for _, rv := range d.Revisions {
			if rv.File != nil && rv.File.SHA256 == sha {
				return true
			}
		}
	}
	return false
}

func (r *Register) log(e Event) { r.Events = append(r.Events, e) }

// ---------- drawings and revisions ----------

// AddDrawing puts a new customer drawing on the register, with no revisions
// yet. A customer's drawing number is unique within that customer.
func (r *Register) AddDrawing(customer, number, title, partNumber, by, on string) (Drawing, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return Drawing{}, err
	}
	d := Drawing{Customer: clean(customer), Number: clean(number), Title: clean(title), PartNumber: clean(partNumber), Revisions: []Revision{}}
	for _, f := range []struct {
		name, v string
		req     bool
	}{{"the customer", d.Customer, true}, {"the drawing number", d.Number, true}, {"the title", d.Title, false}, {"the part number", d.PartNumber, false}} {
		if err := checkText(f.name, f.v, f.req); err != nil {
			return Drawing{}, err
		}
	}
	if len(r.Find(d.Customer, d.Number)) > 0 {
		return Drawing{}, fmt.Errorf("%s drawing %s is already on the register", d.Customer, d.Number)
	}
	d.ID = r.NextDrawing
	r.NextDrawing++
	r.Drawings = append(r.Drawings, d)
	r.log(Event{On: on, Kind: "drawing-added", Actor: by, DrawingID: d.ID, Detail: d.Customer + " " + d.Number})
	return d, nil
}

// EditDrawing corrects a drawing's title or part number. The customer and the
// drawing number are its identity and are not editable: a wrong one is a new
// drawing, not an edit.
func (r *Register) EditDrawing(id int, title, partNumber, by, on string) (Drawing, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return Drawing{}, err
	}
	d, err := r.Drawing(id)
	if err != nil {
		return Drawing{}, err
	}
	title, partNumber = clean(title), clean(partNumber)
	if err := checkText("the title", title, false); err != nil {
		return Drawing{}, err
	}
	if err := checkText("the part number", partNumber, false); err != nil {
		return Drawing{}, err
	}
	d.Title, d.PartNumber = title, partNumber
	r.log(Event{On: on, Kind: "drawing-edited", Actor: by, DrawingID: id, Detail: fmt.Sprintf("title %q, part %q", title, partNumber)})
	return *d, nil
}

// AddRevision records a revision received from the customer. It always starts
// pending: receiving a drawing is not approving it (ISO 9001:2015 7.5.2 c,
// review and approval for suitability and adequacy).
func (r *Register) AddRevision(id int, rev, receivedOn, receivedVia, change, by, on string) (Revision, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return Revision{}, err
	}
	d, err := r.Drawing(id)
	if err != nil {
		return Revision{}, err
	}
	rv := Revision{Rev: clean(rev), Status: Pending, ReceivedOn: strings.TrimSpace(receivedOn), ReceivedVia: clean(receivedVia), Change: clean(change)}
	if rv.ReceivedOn == "" {
		rv.ReceivedOn = on
	}
	if rv.Rev == "" {
		return Revision{}, fmt.Errorf("the revision label is required")
	}
	if len(rv.Rev) > 20 {
		return Revision{}, fmt.Errorf("a revision label of more than 20 characters is not a revision label")
	}
	if err := CheckDay(rv.ReceivedOn); err != nil {
		return Revision{}, err
	}
	if err := checkText("where it came from", rv.ReceivedVia, false); err != nil {
		return Revision{}, err
	}
	if err := checkText("what changed", rv.Change, false); err != nil {
		return Revision{}, err
	}
	if _, err := d.Revision(rv.Rev); err == nil {
		return Revision{}, fmt.Errorf("drawing %s already has a revision %s", d.Number, rv.Rev)
	}
	for _, old := range d.Revisions {
		if old.Seq >= rv.Seq {
			rv.Seq = old.Seq + 1
		}
	}
	if rv.Seq == 0 {
		rv.Seq = 1
	}
	d.Revisions = append(d.Revisions, rv)
	r.log(Event{On: on, Kind: "revision-received", Actor: by, DrawingID: id, Rev: rv.Rev, Detail: joinNonEmpty(rv.Change, rv.ReceivedVia)})
	return rv, nil
}

// AttachFile records the uploaded file for a pending revision. Once a revision
// is released its file is frozen: changing the bytes behind a released
// revision would be a change nobody reviewed.
func (r *Register) AttachFile(id int, rev string, f FileRef, by, on string) error {
	by, on, err := stamp(by, on)
	if err != nil {
		return err
	}
	if err := r.CanAttach(id, rev); err != nil {
		return err
	}
	if len(f.SHA256) != 64 || f.Size <= 0 {
		return fmt.Errorf("the file reference is incomplete")
	}
	f.Name = clean(f.Name)
	if f.Name == "" {
		f.Name = "drawing"
	}
	d, _ := r.Drawing(id)
	rv, _ := d.Revision(rev)
	replaced := rv.File != nil
	rv.File = &f
	detail := fmt.Sprintf("%s, %d bytes, sha256 %s", f.Name, f.Size, f.SHA256[:12])
	if replaced {
		detail = "replaced: " + detail
	}
	r.log(Event{On: on, Kind: "file-attached", Actor: by, DrawingID: id, Rev: rv.Rev, Detail: detail})
	return nil
}

// CanAttach says whether a file may be attached to this revision now, so the
// caller can refuse an upload before it stores any bytes.
func (r *Register) CanAttach(id int, rev string) error {
	d, err := r.Drawing(id)
	if err != nil {
		return err
	}
	rv, err := d.Revision(rev)
	if err != nil {
		return err
	}
	if rv.Status != Pending {
		return fmt.Errorf("revision %s is %s: its file was frozen when it was released; a changed drawing is a new revision", rv.Rev, rv.Status)
	}
	return nil
}

// Change is what a release or a withdrawal did to the floor: the revisions it
// made obsolete, the copies of them still out that must now be recalled, and
// the open jobs still bound to them.
type Change struct {
	Drawing    Drawing  `json:"drawing"`
	Released   string   `json:"released,omitempty"`
	Superseded []string `json:"superseded"`
	Recall     []Copy   `json:"recall"`
	Rebind     []Job    `json:"rebind"`
}

// Release approves a pending revision and makes it the one revision the floor
// may work to. Every earlier revision that is still active or pending becomes
// obsolete in the same step, so there is never a moment with two current
// revisions (ISO 9001:2015 7.5.3.2 c, control of changes; 7.5.2 c, approval).
func (r *Register) Release(id int, rev, approvedBy, on string) (Change, error) {
	approvedBy, on, err := stamp(approvedBy, on)
	if err != nil {
		return Change{}, err
	}
	d, err := r.Drawing(id)
	if err != nil {
		return Change{}, err
	}
	rv, err := d.Revision(rev)
	if err != nil {
		return Change{}, err
	}
	if rv.Status != Pending {
		return Change{}, fmt.Errorf("revision %s is already %s; only a pending revision can be released", rv.Rev, rv.Status)
	}
	if DaysBetween(rv.ReceivedOn, on) < 0 {
		return Change{}, fmt.Errorf("revision %s cannot be released on %s, before it was received on %s", rv.Rev, on, rv.ReceivedOn)
	}
	if a := d.Active(); a != nil && a.Seq > rv.Seq {
		return Change{}, fmt.Errorf("revision %s was entered before the released revision %s; releasing it would roll the drawing back", rv.Rev, a.Rev)
	}

	ch := Change{Released: rv.Rev}
	for i := range d.Revisions {
		old := &d.Revisions[i]
		if old.Seq < rv.Seq && old.Status != Obsolete {
			old.Status = Obsolete
			old.ObsoletedOn = on
			old.ObsoleteReason = "superseded by " + rv.Rev
			ch.Superseded = append(ch.Superseded, old.Rev)
		}
	}
	rv.Status = Active
	rv.ApprovedBy = approvedBy
	rv.ReleasedOn = on
	r.log(Event{On: on, Kind: "released", Actor: approvedBy, DrawingID: id, Rev: rv.Rev, Detail: supersededDetail(ch.Superseded)})
	r.fillFallout(d, &ch)
	return ch, nil
}

// Withdraw makes every revision of a drawing obsolete with no replacement: the
// customer has cancelled the part, or put the drawing on hold.
func (r *Register) Withdraw(id int, reason, by, on string) (Change, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return Change{}, err
	}
	reason = clean(reason)
	if err := checkText("the reason", reason, true); err != nil {
		return Change{}, err
	}
	d, err := r.Drawing(id)
	if err != nil {
		return Change{}, err
	}
	var ch Change
	for i := range d.Revisions {
		rv := &d.Revisions[i]
		if rv.Status != Obsolete {
			rv.Status = Obsolete
			rv.ObsoletedOn = on
			rv.ObsoleteReason = "withdrawn: " + reason
			ch.Superseded = append(ch.Superseded, rv.Rev)
		}
	}
	if len(ch.Superseded) == 0 {
		return Change{}, fmt.Errorf("drawing %s has no current or pending revision to withdraw", d.Number)
	}
	r.log(Event{On: on, Kind: "withdrawn", Actor: by, DrawingID: id, Detail: reason + "; " + supersededDetail(ch.Superseded)})
	r.fillFallout(d, &ch)
	return ch, nil
}

func (r *Register) fillFallout(d *Drawing, ch *Change) {
	ch.Recall, ch.Rebind = []Copy{}, []Job{}
	if ch.Superseded == nil {
		ch.Superseded = []string{}
	}
	for _, c := range r.Copies {
		if c.DrawingID == d.ID && c.Status == Issued && revIsObsolete(d, c.Rev) {
			ch.Recall = append(ch.Recall, c)
		}
	}
	for _, j := range r.Jobs {
		if j.DrawingID == d.ID && j.Status == Open && revIsObsolete(d, j.Rev) {
			ch.Rebind = append(ch.Rebind, j)
		}
	}
	ch.Drawing = *d
}

func revIsObsolete(d *Drawing, rev string) bool {
	rv, err := d.Revision(rev)
	return err == nil && rv.Status == Obsolete
}

func supersededDetail(revs []string) string {
	if len(revs) == 0 {
		return "first release"
	}
	return "made obsolete: " + strings.Join(revs, ", ")
}

func joinNonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// ---------- controlled copies ----------

// IssueCopy logs a numbered controlled copy of the active revision going to a
// place on the floor. Only the active revision can be issued, so the floor only
// ever receives the current one (ISO 9001:2015 7.5.3.1 a, available where it is
// needed; 7.5.3.2 a, distribution).
func (r *Register) IssueCopy(id int, issuedTo, by, on string) (Copy, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return Copy{}, err
	}
	issuedTo = clean(issuedTo)
	if err := checkText("where the copy is going", issuedTo, true); err != nil {
		return Copy{}, err
	}
	d, err := r.Drawing(id)
	if err != nil {
		return Copy{}, err
	}
	a := d.Active()
	if a == nil {
		return Copy{}, fmt.Errorf("drawing %s has no released revision; release one before issuing copies", d.Number)
	}
	if DaysBetween(a.ReleasedOn, on) < 0 {
		return Copy{}, fmt.Errorf("revision %s was released on %s; a copy cannot be issued on %s", a.Rev, a.ReleasedOn, on)
	}
	c := Copy{No: r.NextCopy, DrawingID: id, Rev: a.Rev, IssuedTo: issuedTo, IssuedBy: by, IssuedOn: on, Status: Issued}
	r.NextCopy++
	r.Copies = append(r.Copies, c)
	r.log(Event{On: on, Kind: "copy-issued", Actor: by, DrawingID: id, Rev: a.Rev, CopyNo: c.No, Detail: "to " + issuedTo})
	return c, nil
}

// CloseCopy records a controlled copy coming back, or being destroyed. A copy
// is closed once; after that its line in the log is history.
func (r *Register) CloseCopy(no int, status CopyStatus, by, on string) (Copy, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return Copy{}, err
	}
	if status != Returned && status != Destroyed {
		return Copy{}, fmt.Errorf("a copy is closed as %q or %q, not %q", Returned, Destroyed, status)
	}
	c, err := r.Copy(no)
	if err != nil {
		return Copy{}, err
	}
	if c.Status != Issued {
		return Copy{}, fmt.Errorf("%s was already %s on %s", CopyLabel(no), c.Status, c.ClosedOn)
	}
	if DaysBetween(c.IssuedOn, on) < 0 {
		return Copy{}, fmt.Errorf("%s was issued on %s; it cannot come back on %s", CopyLabel(no), c.IssuedOn, on)
	}
	c.Status, c.ClosedBy, c.ClosedOn = status, by, on
	r.log(Event{On: on, Kind: "copy-" + string(status), Actor: by, DrawingID: c.DrawingID, Rev: c.Rev, CopyNo: no, Detail: "from " + c.IssuedTo})
	return *c, nil
}

// ---------- jobs ----------

// BindResult is a job and anything its owner should know before cutting.
type BindResult struct {
	Job      Job      `json:"job"`
	Warnings []string `json:"warnings"`
}

// OpenJob binds a new job to the drawing's active revision. The revision is
// copied onto the job, so a later release cannot quietly move a job that was
// set up, priced and perhaps part-made against the old one; it shows up as a
// job on an obsolete revision instead.
func (r *Register) OpenJob(number string, id, qty int, by, on string) (BindResult, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return BindResult{}, err
	}
	number = clean(number)
	if err := checkText("the job number", number, true); err != nil {
		return BindResult{}, err
	}
	if qty <= 0 {
		return BindResult{}, fmt.Errorf("the quantity must be at least 1")
	}
	if _, err := r.Job(number); err == nil {
		return BindResult{}, fmt.Errorf("job %s is already on the register", number)
	}
	d, err := r.Drawing(id)
	if err != nil {
		return BindResult{}, err
	}
	a := d.Active()
	if a == nil {
		return BindResult{}, fmt.Errorf("drawing %s has no released revision; a job cannot be bound to a drawing nobody has approved", d.Number)
	}
	j := Job{Number: number, DrawingID: id, Rev: a.Rev, Qty: qty, Status: Open, OpenedOn: on}
	r.Jobs = append(r.Jobs, j)
	r.log(Event{On: on, Kind: "job-opened", Actor: by, DrawingID: id, Rev: a.Rev, Job: number, Detail: fmt.Sprintf("qty %d", qty)})
	return BindResult{Job: j, Warnings: pendingWarnings(d)}, nil
}

// RebindJob moves an open job onto the drawing's current active revision.
func (r *Register) RebindJob(number, by, on string) (BindResult, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return BindResult{}, err
	}
	j, err := r.Job(number)
	if err != nil {
		return BindResult{}, err
	}
	if j.Status != Open {
		return BindResult{}, fmt.Errorf("job %s is closed", j.Number)
	}
	d, err := r.Drawing(j.DrawingID)
	if err != nil {
		return BindResult{}, err
	}
	a := d.Active()
	if a == nil {
		return BindResult{}, fmt.Errorf("drawing %s has no released revision to bind job %s to", d.Number, j.Number)
	}
	if sameKey(a.Rev, j.Rev) {
		return BindResult{}, fmt.Errorf("job %s is already bound to the current revision %s", j.Number, a.Rev)
	}
	from := j.Rev
	j.Rev = a.Rev
	r.log(Event{On: on, Kind: "job-rebound", Actor: by, DrawingID: d.ID, Rev: a.Rev, Job: j.Number, Detail: "from " + from})
	return BindResult{Job: *j, Warnings: pendingWarnings(d)}, nil
}

// CloseJob marks a job finished. A job finished on a revision that has since
// gone obsolete closes normally: it was right when it was made.
func (r *Register) CloseJob(number, by, on string) (Job, error) {
	by, on, err := stamp(by, on)
	if err != nil {
		return Job{}, err
	}
	j, err := r.Job(number)
	if err != nil {
		return Job{}, err
	}
	if j.Status != Open {
		return Job{}, fmt.Errorf("job %s is already closed", j.Number)
	}
	if DaysBetween(j.OpenedOn, on) < 0 {
		return Job{}, fmt.Errorf("job %s was opened on %s; it cannot close on %s", j.Number, j.OpenedOn, on)
	}
	j.Status, j.ClosedOn = Closed, on
	r.log(Event{On: on, Kind: "job-closed", Actor: by, DrawingID: j.DrawingID, Rev: j.Rev, Job: j.Number})
	return *j, nil
}

func pendingWarnings(d *Drawing) []string {
	out := []string{}
	for _, p := range d.NewerPending() {
		out = append(out, fmt.Sprintf("revision %s of drawing %s was received on %s and is not yet reviewed: confirm with the customer which revision this order is for before cutting", p.Rev, d.Number, p.ReceivedOn))
	}
	return out
}
