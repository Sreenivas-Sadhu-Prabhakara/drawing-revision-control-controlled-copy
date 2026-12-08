package drawings

import (
	"fmt"
	"sort"
	"strings"
)

// Verdict is the answer to "may I work to this?".
type Verdict string

const (
	Current    Verdict = "current"    // the released revision: go ahead
	Superseded Verdict = "superseded" // obsolete: stop, get the current one
	NotYet     Verdict = "pending"    // received but not released: stop, it is not approved
	Unknown    Verdict = "unknown"    // not on the register at all: stop, find out
	Ambiguous  Verdict = "ambiguous"  // the number belongs to more than one customer
)

// Check is the answer at the machine. Proceed is true only for Current.
type Check struct {
	Verdict  Verdict  `json:"verdict"`
	Proceed  bool     `json:"proceed"`
	Message  string   `json:"message"`
	Drawing  *Drawing `json:"drawing,omitempty"`
	Asked    string   `json:"asked"`
	Current  string   `json:"current"`
	Pending  []string `json:"pending"`
	Copy     *Copy    `json:"copy,omitempty"`
	Matches  []string `json:"matches,omitempty"`
	Released string   `json:"released,omitempty"`
}

// Verify answers for a drawing number and the revision printed on the paper in
// someone's hand. This is the identification of the current revision that
// ISO 9001:2015 7.5.3.2 c (control of changes) and 7.5.3.1 (available where
// needed, protected from improper use) call for, done at the point of use.
func (r *Register) Verify(customer, number, rev string) Check {
	ch := Check{Asked: clean(rev), Pending: []string{}}
	if clean(number) == "" || ch.Asked == "" {
		ch.Verdict = Unknown
		ch.Message = "Give the drawing number and the revision printed on the drawing."
		return ch
	}
	found := r.Find(customer, number)
	switch {
	case len(found) == 0:
		ch.Verdict = Unknown
		ch.Message = fmt.Sprintf("Drawing %s is not on the register. Do not work to it until document control has entered it.", clean(number))
		return ch
	case len(found) > 1:
		ch.Verdict = Ambiguous
		for _, d := range found {
			ch.Matches = append(ch.Matches, d.Customer)
		}
		ch.Message = fmt.Sprintf("Drawing number %s is used by more than one customer (%s). Say which customer.", clean(number), strings.Join(ch.Matches, ", "))
		return ch
	}
	d := found[0]
	cp := *d
	ch.Drawing = &cp
	if a := d.Active(); a != nil {
		ch.Current = a.Rev
		ch.Released = a.ReleasedOn
	}
	for _, p := range d.NewerPending() {
		ch.Pending = append(ch.Pending, p.Rev)
	}
	rv, err := d.Revision(rev)
	switch {
	case err != nil:
		ch.Verdict = Unknown
		ch.Message = fmt.Sprintf("Drawing %s has no revision %s on the register. %s", d.Number, ch.Asked, currentLine(ch))
	case rv.Status == Active:
		ch.Verdict, ch.Proceed = Current, true
		ch.Message = fmt.Sprintf("Revision %s is the current released revision of %s, released %s.", rv.Rev, d.Number, rv.ReleasedOn)
		if len(ch.Pending) > 0 {
			ch.Message += fmt.Sprintf(" Note: revision %s has been received from the customer and is awaiting review.", strings.Join(ch.Pending, ", "))
		}
	case rv.Status == Pending:
		ch.Verdict = NotYet
		ch.Message = fmt.Sprintf("Revision %s was received on %s but has not been reviewed and released. Do not work to it yet. %s", rv.Rev, rv.ReceivedOn, currentLine(ch))
	default:
		ch.Verdict = Superseded
		ch.Message = fmt.Sprintf("Revision %s is OBSOLETE since %s (%s). Do not work to it. %s", rv.Rev, rv.ObsoletedOn, rv.ObsoleteReason, currentLine(ch))
	}
	return ch
}

// VerifyCopy answers for a controlled-copy number read off the stamp. A copy
// that has been returned or destroyed should not be on the floor at all.
func (r *Register) VerifyCopy(no int) Check {
	c, err := r.Copy(no)
	if err != nil {
		return Check{Verdict: Unknown, Pending: []string{}, Asked: CopyLabel(no),
			Message: fmt.Sprintf("%s was never issued. A copy with that number on it is not a controlled copy.", CopyLabel(no))}
	}
	d, err := r.Drawing(c.DrawingID)
	if err != nil {
		return Check{Verdict: Unknown, Pending: []string{}, Asked: CopyLabel(no), Message: err.Error()}
	}
	ch := r.Verify(d.Customer, d.Number, c.Rev)
	cp := *c
	ch.Copy = &cp
	if c.Status != Issued {
		ch.Proceed = false
		ch.Message = fmt.Sprintf("%s was %s on %s and should not be on the floor. ", CopyLabel(no), c.Status, c.ClosedOn) + ch.Message
	}
	return ch
}

func currentLine(ch Check) string {
	if ch.Current == "" {
		return "There is no released revision of this drawing."
	}
	return fmt.Sprintf("The current revision is %s.", ch.Current)
}

// ---------- floor exposure ----------

// Severity orders findings: Stop before Act before Watch.
type Severity string

const (
	Stop  Severity = "stop"  // someone may be making scrap now
	Act   Severity = "act"   // will become a stop if nobody acts
	Watch Severity = "watch" // a gap in the record
)

// Finding is one thing on the exposure board.
type Finding struct {
	Severity  Severity `json:"severity"`
	Kind      string   `json:"kind"`
	DrawingID int      `json:"drawingId"`
	Customer  string   `json:"customer"`
	Number    string   `json:"number"`
	Rev       string   `json:"rev"`
	Current   string   `json:"current"`
	CopyNo    int      `json:"copyNo,omitempty"`
	IssuedTo  string   `json:"issuedTo,omitempty"`
	Job       string   `json:"job,omitempty"`
	Since     string   `json:"since"`
	Days      int      `json:"days"`
	Message   string   `json:"message"`
}

// Summary counts the register and the board.
type Summary struct {
	Drawings  int `json:"drawings"`
	NoActive  int `json:"noActive"`
	CopiesOut int `json:"copiesOut"`
	OpenJobs  int `json:"openJobs"`
	Stop      int `json:"stop"`
	Act       int `json:"act"`
	Watch     int `json:"watch"`
}

// Exposure is every way the floor could be working to the wrong revision on
// asOf, worst first:
//
//   - stop: an open job bound to an obsolete revision;
//   - stop: a controlled copy of an obsolete revision still out on the floor;
//   - act:  a newer revision received but not reviewed, for a drawing the floor
//     is working to (it has open jobs or copies out);
//   - watch: a newer revision received but not reviewed, with nothing on the
//     floor yet; and a released revision with no file attached.
func (r *Register) Exposure(asOf string) ([]Finding, Summary) {
	out := []Finding{}
	var sum Summary
	byID := map[int]*Drawing{}
	for i := range r.Drawings {
		byID[r.Drawings[i].ID] = &r.Drawings[i]
	}
	onFloor := map[int]bool{}

	for _, j := range r.Jobs {
		if j.Status != Open {
			continue
		}
		sum.OpenJobs++
		onFloor[j.DrawingID] = true
		d := byID[j.DrawingID]
		if d == nil {
			continue
		}
		if rv, err := d.Revision(j.Rev); err == nil && rv.Status == Obsolete {
			f := finding(Stop, "job-on-obsolete", d, rv, asOf)
			f.Job = j.Number
			f.Message = fmt.Sprintf("Job %s (qty %d) is bound to %s, obsolete since %s. Stop and rebind it to %s, or confirm with the customer that the order is for %s.",
				j.Number, j.Qty, rv.Rev, rv.ObsoletedOn, orNone(f.Current), rv.Rev)
			out = append(out, f)
		}
	}
	for _, c := range r.Copies {
		if c.Status != Issued {
			continue
		}
		sum.CopiesOut++
		onFloor[c.DrawingID] = true
		d := byID[c.DrawingID]
		if d == nil {
			continue
		}
		if rv, err := d.Revision(c.Rev); err == nil && rv.Status == Obsolete {
			f := finding(Stop, "copy-obsolete", d, rv, asOf)
			f.CopyNo, f.IssuedTo = c.No, c.IssuedTo
			f.Message = fmt.Sprintf("%s of %s rev %s is still at %s. Recall it and mark it returned or destroyed.", CopyLabel(c.No), d.Number, rv.Rev, c.IssuedTo)
			out = append(out, f)
		}
	}
	for i := range r.Drawings {
		d := &r.Drawings[i]
		sum.Drawings++
		a := d.Active()
		if a == nil {
			sum.NoActive++
		}
		for _, p := range d.NewerPending() {
			sev := Watch
			why := "Nothing is on the floor for this drawing yet."
			if onFloor[d.ID] {
				sev = Act
				why = "Jobs or copies are on the floor against the current revision."
			}
			f := finding(sev, "pending-review", d, &p, asOf)
			f.Since = p.ReceivedOn
			f.Days = DaysBetween(p.ReceivedOn, asOf)
			f.Message = fmt.Sprintf("Revision %s received %s has not been reviewed and released. %s", p.Rev, p.ReceivedOn, why)
			out = append(out, f)
		}
		if a != nil && a.File == nil {
			f := finding(Watch, "no-file", d, a, asOf)
			f.Since = a.ReleasedOn
			f.Days = DaysBetween(a.ReleasedOn, asOf)
			f.Message = fmt.Sprintf("Released revision %s has no drawing file attached, so a print cannot be checked against it.", a.Rev)
			out = append(out, f)
		}
	}

	rank := map[Severity]int{Stop: 0, Act: 1, Watch: 2}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Severity] != rank[out[j].Severity] {
			return rank[out[i].Severity] < rank[out[j].Severity]
		}
		return out[i].Days > out[j].Days
	})
	for _, f := range out {
		switch f.Severity {
		case Stop:
			sum.Stop++
		case Act:
			sum.Act++
		default:
			sum.Watch++
		}
	}
	return out, sum
}

func finding(sev Severity, kind string, d *Drawing, rv *Revision, asOf string) Finding {
	f := Finding{Severity: sev, Kind: kind, DrawingID: d.ID, Customer: d.Customer, Number: d.Number, Rev: rv.Rev, Since: rv.ObsoletedOn}
	if a := d.Active(); a != nil {
		f.Current = a.Rev
	}
	if f.Since != "" {
		f.Days = DaysBetween(f.Since, asOf)
	}
	return f
}

func orNone(rev string) string {
	if rev == "" {
		return "a released revision (there is none yet)"
	}
	return rev
}
