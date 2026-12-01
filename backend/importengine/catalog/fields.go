// How a request is flattened into fields for comparing ("url",
// "header.authorization", "body.text"), and how picked fields are taken from
// the spec's version of a request (Take). Header and form field names are
// matched case-insensitively; repeated names get #2, #3.

package catalog

import (
	"iter"
	"maps"
	"strconv"
	"strings"
)

// Fields flattens a request into the named values the diff compares.
func (r Request) Fields() map[string]string {
	f := map[string]string{
		"name":      r.Name,
		"method":    r.Method,
		"url":       r.URL,
		"body.type": string(r.Body.Type),
	}
	if r.Body.Text != "" {
		f["body.text"] = r.Body.Text
	}
	for key, h := range indexed(r.Headers) {
		f["header."+key] = h.Value
	}
	for key, h := range indexed(r.Body.Fields) {
		f["body.field."+key] = h.Value
	}
	if r.Auth != nil {
		f["auth.type"] = r.Auth.Type
		f["auth.in"] = r.Auth.In
		f["auth.name"] = r.Auth.Name
		f["auth.value"] = r.Auth.Value
	}
	for name, v := range r.Variables {
		f["var."+name] = v
	}
	return f
}

// Take returns mine with the given fields replaced by theirs: a field theirs
// lacks is removed. Headers and form fields keep mine's order; new ones are
// added in theirs' order, with theirs' spelling.
func Take(mine, theirs Request, fields []string) Request {
	out := mine
	want := map[string]bool{}
	for _, f := range fields {
		want[f] = true
	}
	tf := theirs.Fields()
	if want["name"] {
		out.Name = theirs.Name
	}
	if want["method"] {
		out.Method = theirs.Method
	}
	if want["url"] {
		out.URL = theirs.URL
	}
	if want["body.type"] {
		out.Body.Type = theirs.Body.Type
	}
	if want["body.text"] {
		out.Body.Text = tf["body.text"]
	}
	out.Headers = takePairs(mine.Headers, theirs.Headers, "header.", want)
	out.Body.Fields = takePairs(mine.Body.Fields, theirs.Body.Fields, "body.field.", want)
	if want["auth.type"] || want["auth.in"] || want["auth.name"] || want["auth.value"] {
		out.Auth = theirs.Auth
	}
	for f := range want {
		name, ok := strings.CutPrefix(f, "var.")
		if !ok {
			continue
		}
		if out.Variables == nil {
			out.Variables = map[string]string{}
		}
		if v, ok := theirs.Variables[name]; ok {
			out.Variables[name] = v
		} else {
			delete(out.Variables, name)
		}
	}
	return out
}

func takePairs(mine, theirs []Header, prefix string, want map[string]bool) []Header {
	theirsByKey := indexed(theirs)
	var out []Header
	kept := map[string]bool{}
	for key, h := range orderedIndexed(mine) {
		kept[key] = true
		if !want[prefix+key] {
			out = append(out, h)
			continue
		}
		if t, ok := theirsByKey[key]; ok {
			out = append(out, t)
		}
	}
	for key, h := range orderedIndexed(theirs) {
		if !kept[key] && want[prefix+key] {
			out = append(out, h)
		}
	}
	return out
}

// indexed keys name/value pairs by lower-cased name; a repeated name gets
// "#2", "#3" in the order it appears.
func indexed(pairs []Header) map[string]Header {
	return maps.Collect(orderedIndexed(pairs))
}

func orderedIndexed(pairs []Header) iter.Seq2[string, Header] {
	return func(yield func(string, Header) bool) {
		seen := map[string]int{}
		for _, p := range pairs {
			key := strings.ToLower(strings.TrimSpace(p.Name))
			seen[key]++
			if n := seen[key]; n > 1 {
				key += "#" + strconv.Itoa(n)
			}
			if !yield(key, p) {
				return
			}
		}
	}
}
