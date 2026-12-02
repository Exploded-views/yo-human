package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Exploded-views/yo-human/internal/channel"
	"github.com/Exploded-views/yo-human/internal/core"
	"github.com/Exploded-views/yo-human/internal/problem"
	"github.com/Exploded-views/yo-human/internal/secrets"
)

// redacted replaces a stored secret value found in a message.
const redacted = "REDACTED"

// minRedact is the shortest value that is redacted. A shorter stored value (a username, a short id)
// turns up in ordinary words, so it is not matched. A provider-issued credential is longer, and
// redact warns of any shorter entry by name so that a real one can be rotated.
const minRedact = 12

// secretValues reads the secrets file once per run.
func (e *env) secretValues() (map[string]string, error) {
	if e.secretVals != nil {
		return e.secretVals, nil
	}
	vals, err := secrets.Load(e.secretsFile())
	if err == nil {
		e.secretVals = vals
	}
	return vals, err
}

// messageFields are the text fields of m that reach a channel.
func messageFields(m *channel.Message) []*string {
	fields := []*string{&m.Title, &m.Ask, &m.Body, &m.Link, &m.DedupKey, &m.Project, &m.Agent}
	for i := range m.Actions {
		fields = append(fields, &m.Actions[i].Label, &m.Actions[i].URL)
	}
	return fields
}

// warnShort warns once for each stored entry whose value is non-empty and shorter than minRedact,
// in name order, by name only. It reads the stored values alone, never a message, so it is no
// oracle for a guess.
func (e *env) warnShort(vals map[string]string) {
	names := make([]string, 0, len(vals))
	for name := range vals {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if n := len(vals[name]); n > 0 && n < minRedact {
			e.warn([]*problem.Problem{problem.Configf(
				"secret %q is shorter than %d bytes, so it is not redacted from messages",
				fmt.Sprintf("a secret value of %d bytes or more", minRedact),
				"if it is a real secret, have the human rotate it to a long random value; "+
					"if it is not a secret, nothing is needed", name, minRedact)})
		}
	}
}

// redact replaces every stored secret value in the fields, longest first, and reports whether it
// replaced any. It warns once for each stored entry too short to match (see warnShort); whether a
// message held a value is warned of by warnRedacted.
func (e *env) redact(fields ...*string) (bool, error) {
	vals, err := e.secretValues()
	if err != nil {
		return false, err
	}
	e.warnShort(vals)
	names := make([]string, 0, len(vals))
	for name := range vals {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		return len(vals[names[i]]) > len(vals[names[j]]) || (len(vals[names[i]]) == len(vals[names[j]]) && names[i] < names[j])
	})
	found := false
	for _, name := range names {
		if v := vals[name]; len(v) >= minRedact && replaceIn(fields, v) {
			found = true
		}
	}
	return found, nil
}

// warnRedacted warns that a message held a secret value, once the call has sent or queued
// something. It never names the secret, and a call that sent nothing (a noop resolve, a suppressed
// repeat) says nothing: the warning must not tell a caller which guess matched which secret. The
// short-value warning in redact depends only on what is stored, never on the message text, so it
// is no oracle either.
func (e *env) warnRedacted(found bool, res core.Result) {
	if !found || res.Status == "" || res.Status == core.StatusNoop || res.Status == core.StatusSuppressed {
		return
	}
	e.warn([]*problem.Problem{problem.Usagef("warning: the message held the value of a secret; it was replaced with %s before it was queued",
		"a message that says where a secret is, never its value",
		"never put a secret in a message; tell the human a secret may be exposed so they can check and rotate it", redacted)})
}

// replaceIn replaces v in every field and reports whether any held it.
func replaceIn(fields []*string, v string) bool {
	hit := false
	for _, f := range fields {
		if strings.Contains(*f, v) {
			*f, hit = strings.ReplaceAll(*f, v, redacted), true
		}
	}
	return hit
}
