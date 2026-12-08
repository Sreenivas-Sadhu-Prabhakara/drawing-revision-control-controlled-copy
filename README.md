# Drawing Revision Control & Controlled-Copy Register

A free, single-binary tool for job shops that make parts to customer drawings. It keeps **one released revision per drawing** and makes the earlier revisions obsolete in the same step. It **numbers and logs every controlled copy** issued to the floor, and **binds every job to the revision it is made to**. When a drawing changes, it tells you which copies to recall and which jobs to stop.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/), a set of free, open-source tools for micro and small businesses in India and the Philippines.
Explainer: <https://sreenivas-sadhu-prabhakara.github.io/drawing-revision-control-controlled-copy/>

## What it does

- **Drawings and revisions.** You register each customer drawing (customer, the customer's drawing number, title, part number). For each revision you record when it arrived, how it arrived and what changed, and you upload the file. Files are stored beside the data file under their SHA-256 hash.
- **Pending, then released.** A new revision starts as *pending*. Nobody can issue it or bind a job to it until someone reviews it and releases it, and the tool records that person as the approver. Releasing it makes every earlier active or pending revision **obsolete in the same step**. Once a revision is released, its file is frozen.
- **Controlled copies.** Only the active revision can be issued. Each copy gets a number (`CC-0007`) and a printable stamp, and the log records where it went, who issued it and when. When its revision goes obsolete, the copy goes on the recall list until it is marked returned or destroyed.
- **Jobs bound to a revision.** A job takes the active revision when it is opened and keeps it. A later release puts the job on the **job on an obsolete revision** list. Someone then has to rebind it or confirm the order with the customer. The tool never moves a job silently.
- **Check before you cut.** Enter a drawing number and the revision on the paper, or a copy number. The tool answers *current*, *obsolete*, *not released* or *not on the register*.
- **Floor exposure board.** The worst problems come first:
  - **stop:** open jobs on obsolete revisions, and obsolete copies still out on the floor
  - **act:** unreviewed new revisions for drawings the floor is working to
  - **watch:** unreviewed revisions with nothing on the floor yet, and released revisions with no file attached
- **History and exports.** Every change is signed and dated, and the history is only ever added to. You can export four CSVs: the master list, the controlled-copy log, the job bindings and the history. Cells that a spreadsheet would treat as formulas are neutralised.

## Who it's for

Job shops and small machining, fabrication and sheet-metal units that make parts to drawings their customers revise often, in India, the Philippines or anywhere else. It suits shops where drawings live in email threads and shared folders and nobody's job is document control.

## The named rules it implements

| Rule | What the tool does |
| --- | --- |
| ISO 9001:2015 7.5.2: review and approval of documented information | New revisions start as pending. Release requires a named approver and a date. |
| ISO 9001:2015 7.5.3.1: available and suitable where and when needed | Only the active revision can be issued. The tool answers "check before you cut" at the machine. |
| ISO 9001:2015 7.5.3.2: distribution, access, retrieval and use | A numbered controlled-copy log covering issue, return and destruction. |
| ISO 9001:2015 7.5.3.2: control of changes (version control) | One active revision per drawing. A release supersedes earlier revisions atomically, and released files are frozen. |
| ISO 9001:2015 7.5.3.1 b: protected from improper use (ISO 9001:2008 4.2.3 g stated it explicitly: prevent the unintended use of obsolete documents) | Recall list for obsolete copies, a list of jobs on obsolete revisions, and obsolete revisions kept and marked. |
| ISO 9001:2015 7.5.3: documented information of external origin | Each drawing is recorded against its customer, with the customer's own number and revision label and how it arrived. |
| ISO 9001:2015 7.5.3.2: retention and disposition | Append-only history and CSV exports. |

## Install and run

You need Go 1.25 or later. There are no dependencies outside the standard library.

```sh
go build -o drawing-revision-control-controlled-copy .
./drawing-revision-control-controlled-copy             # open http://127.0.0.1:8080/
./drawing-revision-control-controlled-copy -addr 127.0.0.1:8137 -data /backup/drawings.json
go test ./...
```

The tool stores `drawing-revision-control-controlled-copy-data.json`, plus the uploaded drawings in `drawing-revision-control-controlled-copy-data-files/`, both readable only by their owner. Back up both. The tool listens on loopback by default and makes no outbound network calls.

Code layout:

- `internal/drawings/`: the pure register logic and its tests
- `server.go`: the JSON API
- `store.go`: the atomic JSON file and the content-addressed file store
- `web/`: the embedded interface
- `docs/`: the GitHub Pages explainer

## Scope and accuracy

- **What this tool is and is not.** It supports the controls in ISO 9001 clause 7.5. It does not make a shop compliant, and ISO certification is voluntary. Customer-specific requirements (automotive, aerospace, a supplier quality manual) can go further. Check them.
- **No drawing comparison.** The SHA-256 hash shows that a file has not changed since it was attached. It does not show what changed between revisions.
- **Revision order is entry order.** "Supersedes" follows the order revisions were entered, not their labels. Customers letter, number and restart revisions in too many ways for the labels to sort reliably. A revision entered *before* the current released one cannot be released, because that would roll the drawing back.
- **No user accounts.** The name on a change is whatever was typed in the "Your name" field. Keep the tool on loopback, or on a trusted shop LAN only.
- **Cannot see uncontrolled copies.** It cannot see photocopies or prints made straight from email. That is why each controlled copy carries a number: a print without one is not controlled.
- **No CSV import.** There is no CSV import and no multi-site support. A withdrawn drawing cannot be reinstated: enter a new revision and release it.
- **Judgement calls made in this build:**
  - Uploads are capped at 64 MiB.
  - A job may be opened while a newer revision is pending. The tool allows it with a warning, because the order may genuinely be for the released revision.
  - A job finished on a revision that later goes obsolete closes normally.

## Licence

MIT. See [LICENSE](LICENSE).
