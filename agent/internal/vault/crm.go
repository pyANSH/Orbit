// SPDX-License-Identifier: GPL-3.0-or-later

package vault

import (
	"encoding/json"
	"errors"
	"strings"
)

// The CRM (docs/NOTES.md 11): a record is any note whose front matter says type: person, company, deal, project or
// follow-up, wherever it lies. Setup adds the five folders new records go to, each a database (types, options,
// defaults) with its .base. Nothing else is stored.

// crmKind is one of the five folders.
type crmKind struct {
	typ    string // the value of the type property
	schema Schema // Name is also the folder's and the base's name
	views  string // the .base after its filters
}

func crmText(names ...string) []Field {
	var out []Field
	for _, n := range names {
		out = append(out, Field{Name: n, Type: FText})
	}
	return out
}

var crmKinds = []crmKind{
	{"person", Schema{Name: "People", Description: "People you know or work with",
		Fields: append(crmText("company", "role", "phone", "email"), Field{Name: "last_contact", Type: FDate})}, crmPeople},
	{"company", Schema{Name: "Companies", Description: "Companies and organisations",
		Fields: append(append([]Field{{Name: "website", Type: FURL}}, crmText("phone", "email")...),
			Field{Name: "last_contact", Type: FDate})}, crmCompanies},
	{"deal", Schema{Name: "Deals", Description: "Deals, by stage",
		Fields: append(crmText("company", "person"),
			Field{Name: "stage", Type: FSelect, Options: []string{"lead", "talking", "proposal", "won", "lost"}, Default: "lead"},
			Field{Name: "value", Type: FNumber}, Field{Name: "close", Type: FDate}, Field{Name: "last_contact", Type: FDate})}, crmDeals},
	{"project", Schema{Name: "Projects", Description: "Projects, by status",
		Fields: append(crmText("company", "person", "deal"),
			Field{Name: "status", Type: FSelect, Options: []string{"planned", "active", "paused", "done"}, Default: "planned"},
			Field{Name: "due", Type: FDate})}, crmProjects},
	{"follow-up", Schema{Name: "Follow-ups", Description: "What to do next, and when",
		Fields: append(crmText("about"), Field{Name: "due", Type: FDate},
			Field{Name: "status", Type: FSelect, Options: []string{"open", "done"}, Default: "open"})}, crmFollowUps},
}

// crmFile is one file that setup writes.
type crmFile struct{ path, content string }

// crmFiles are the files of the CRM, in the order they are written.
func crmFiles() []crmFile {
	var out []crmFile
	for _, k := range crmKinds {
		s := k.schema
		s.Fields = append([]Field{{Name: "type", Type: FSelect, Options: []string{k.typ}, Default: k.typ}}, s.Fields...)
		b, _ := json.MarshalIndent(s, "", "  ")
		dir := "CRM/" + s.Name + "/"
		filters := "filters:\n  and:\n    - 'type == \"" + k.typ + "\"'\n    - '!file.name.startsWith(\"_\")'\n"
		out = append(out, crmFile{dir + SchemaFile, string(b) + "\n"}, crmFile{dir + s.Name + BaseExt, filters + k.views})
	}
	return out
}

// SetupCRM writes the CRM's files that aren't there yet. One that exists, in any spelling of its case, is never
// written, moved or renamed: it is in kept. Running it again after an error finishes the job.
func (v *Vault) SetupCRM(o Origin) (created, kept []string, err error) {
	created, kept = []string{}, []string{}
	v.Rescan() // what another app made a moment ago counts
	for _, f := range crmFiles() {
		_, err := v.PutFileBy(f.path, strings.NewReader(f.content), true, o)
		switch {
		case err == nil:
			created = append(created, f.path)
		case errors.Is(err, ErrExists), errors.Is(err, ErrIsDir):
			kept = append(kept, f.path)
		default:
			return created, kept, err
		}
	}
	return created, kept, nil
}

// The .base files after their filters.
const (
	crmPeople = `properties:
  file.name:
    displayName: Name
  company:
    displayName: Company
  role:
    displayName: Role
  phone:
    displayName: Phone
  email:
    displayName: Email
  last_contact:
    displayName: Last contact
views:
  - type: table
    name: People
    order:
      - file.name
      - company
      - role
      - phone
      - email
      - last_contact
    sort:
      - property: file.name
        direction: ASC
  - type: table
    name: Not contacted lately
    filters:
      and:
        - 'if(last_contact, last_contact < today() - "30d", true)'
    order:
      - file.name
      - company
      - phone
      - email
      - last_contact
    sort:
      - property: last_contact
        direction: ASC
`

	crmCompanies = `properties:
  file.name:
    displayName: Name
  website:
    displayName: Website
  phone:
    displayName: Phone
  email:
    displayName: Email
  last_contact:
    displayName: Last contact
views:
  - type: table
    name: Companies
    order:
      - file.name
      - website
      - phone
      - email
      - last_contact
    sort:
      - property: file.name
        direction: ASC
`

	crmDeals = `properties:
  file.name:
    displayName: Name
  company:
    displayName: Company
  person:
    displayName: Person
  stage:
    displayName: Stage
  value:
    displayName: Value
  close:
    displayName: Expected close
views:
  - type: table
    name: Open deals
    filters:
      and:
        - 'stage != "won"'
        - 'stage != "lost"'
    order:
      - file.name
      - company
      - person
      - stage
      - value
      - close
    sort:
      - property: close
        direction: ASC
    summaries:
      value: Sum
  - type: kanban
    name: Pipeline
    groupBy:
      property: stage
      direction: ASC
    groupOrder:
      - lead
      - talking
      - proposal
      - won
      - lost
      - null
    order:
      - file.name
      - company
      - value
      - close
  - type: table
    name: All deals
    order:
      - file.name
      - company
      - person
      - stage
      - value
      - close
    sort:
      - property: file.name
        direction: ASC
`

	crmProjects = `properties:
  file.name:
    displayName: Name
  company:
    displayName: Company
  person:
    displayName: Person
  status:
    displayName: Status
  due:
    displayName: Due
views:
  - type: table
    name: Projects
    order:
      - file.name
      - company
      - person
      - status
      - due
    sort:
      - property: due
        direction: ASC
  - type: kanban
    name: By status
    groupBy:
      property: status
      direction: ASC
    groupOrder:
      - planned
      - active
      - paused
      - done
      - null
    order:
      - file.name
      - company
      - due
`

	crmFollowUps = `properties:
  file.name:
    displayName: Name
  about:
    displayName: About
  due:
    displayName: Due
  status:
    displayName: Status
views:
  - type: table
    name: Open
    filters:
      and:
        - 'status != "done"'
    order:
      - file.name
      - about
      - due
    sort:
      - property: due
        direction: ASC
  - type: table
    name: Due now
    filters:
      and:
        - 'status != "done"'
        - 'if(due, due < today() + "1d", false)'
    order:
      - file.name
      - about
      - due
    sort:
      - property: due
        direction: ASC
  - type: table
    name: Done
    filters:
      and:
        - 'status == "done"'
    order:
      - file.name
      - about
      - due
    sort:
      - property: due
        direction: DESC
`
)
