package panereaders

// JSON values as JavaScript sees them. The readers here are ports of
// alma's server-go/internal/herdr and herdrtranscript, which were written
// against alma's jsonx: objects keep their keys, `Val` of a missing key is
// nil, and trimming follows JavaScript's \s. Only what the readers use
// lives here.

import (
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Object is a JSON object.
type Object struct {
	m map[string]any
}

// NewObject is an empty object.
func NewObject() *Object { return &Object{m: map[string]any{}} }

// Val is the value at key, nil when there is none.
func (o *Object) Val(key string) any {
	if o == nil {
		return nil
	}
	return o.m[key]
}

// Keys are the object's keys, sorted, so walks are stable.
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	out := make([]string, 0, len(o.m))
	for k := range o.m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Parse decodes JSON into Object, []any, string, float64, bool or nil.
func Parse(b []byte) (any, error) {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, err
	}
	return convert(v), nil
}

func convert(v any) any {
	switch t := v.(type) {
	case map[string]any:
		o := &Object{m: make(map[string]any, len(t))}
		for k, vv := range t {
			o.m[k] = convert(vv)
		}
		return o
	case []any:
		out := make([]any, len(t))
		for i, vv := range t {
			out[i] = convert(vv)
		}
		return out
	default:
		return v
	}
}

// AsObject is v as an object.
func AsObject(v any) (*Object, bool) {
	o, ok := v.(*Object)
	return o, ok
}

// objOf is v as an object, nil when it is not one.
func objOf(v any) *Object {
	o, _ := v.(*Object)
	return o
}

// objOrEmpty is `x ?? {}` read for fields: anything not an object has none.
func objOrEmpty(v any) *Object {
	if o := objOf(v); o != nil {
		return o
	}
	return NewObject()
}

// parseLine is core-status.ts parse: a line's JSON when it is an object
// (an array is one to JS, and has none of the fields asked for).
func parseLine(line string) *Object {
	v, err := Parse([]byte(line))
	if err != nil {
		return nil
	}
	if o, ok := AsObject(v); ok {
		return o
	}
	if _, ok := v.([]any); ok {
		return NewObject()
	}
	return nil
}

// blockList is core-status.ts blocks: the content's blocks, objects only.
func blockList(content any) []*Object {
	l, _ := content.([]any)
	out := make([]*Object, 0, len(l))
	for _, b := range l {
		out = append(out, objOrEmpty(b))
	}
	return out
}

// orBlank is JS `v ?? ""` as a string.
func orBlank(v any) string {
	if v == nil {
		return ""
	}
	return ToString(v)
}

// numAt is a numeric field.
func numAt(o *Object, key string) (float64, bool) {
	f, ok := o.Val(key).(float64)
	return f, ok
}

// Truthy is JavaScript truthiness.
func Truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0 && !math.IsNaN(t)
	default:
		return true
	}
}

// ToString is JavaScript's String() for the values JSON holds; "" for an
// object or a list, which the readers never print.
func ToString(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return formatJSNumber(t)
	default:
		return ""
	}
}

// formatJSNumber prints a number the way JavaScript does: integers without
// a fraction, NaN and Infinity as their words.
func formatJSNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// IsJSSpace is JavaScript's \s.
func IsJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ',
		0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// TrimJS is JavaScript's trim().
func TrimJS(s string) string { return strings.TrimFunc(s, IsJSSpace) }

// jsS is JavaScript's \s and jsDot its . without the s flag, for regexps.
const (
	jsS   = `[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`
	jsDot = `[^\n\r\x{2028}\x{2029}]`
)

// jsSpace is the same class as jsS without its brackets, which is how
// alma's screen readers spell it into their own character classes.
const jsSpace = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var isoRE = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?(Z|[+-]\d{2}:\d{2})$`)

// dateParseISO is alma's cron.dateParseISO: Date.parse of an ISO string,
// in ms; ok false where V8 refuses it.
func dateParseISO(s string) (ms float64, ok bool) {
	m := isoRE.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	mo, d, h, mi, sec := atoi(m[2]), atoi(m[3]), atoi(m[4]), atoi(m[5]), atoi(m[6])
	if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 24 || mi > 59 || sec > 59 {
		return 0, false
	}
	if h == 24 && (mi != 0 || sec != 0 || strings.Trim(m[7], "0") != "") {
		return 0, false
	}
	frac := 0
	if m[7] != "" {
		f := m[7]
		for len(f) < 3 {
			f += "0"
		}
		frac = atoi(f)
	}
	// V8 rejects a day past the month's end (2024-02-30).
	t := time.Date(atoi(m[1]), time.Month(mo), d, h, mi, sec, frac*1e6, time.UTC)
	if t.Day() != d && h != 24 {
		return 0, false
	}
	off := 0
	if m[8] != "Z" {
		oh, om := atoi(m[8][1:3]), atoi(m[8][4:6])
		if oh > 23 || om > 59 {
			return 0, false
		}
		off = (oh*60 + om) * 60
		if m[8][0] == '-' {
			off = -off
		}
	}
	return float64(t.UnixMilli() - int64(off)*1000), true
}

// writeJSONString appends s as a JSON string, the way Node prints it.
func writeJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				const hex = "0123456789abcdef"
				b.WriteString(`\u00`)
				b.WriteByte(hex[(r>>4)&0xf])
				b.WriteByte(hex[r&0xf])
				continue
			}
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

// jsonStringList is a list of strings as Node prints it.
func jsonStringList(list []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, s := range list {
		if i > 0 {
			b.WriteByte(',')
		}
		writeJSONString(&b, s)
	}
	b.WriteByte(']')
	return b.String()
}
