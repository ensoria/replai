package envelope

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/ensoria/replai/internal/evalrt"
	"github.com/ensoria/replai/internal/parse"
)

// Error kinds per spec §4.2.
const (
	KindCompile  = "compile"
	KindRuntime  = "runtime"
	KindPanic    = "panic"
	KindTimeout  = "timeout"
	KindInternal = "internal"
)

// MinOutputBytes is the smallest supported positive JSON body limit.
const MinOutputBytes = 256

// Truncation priorities: what gets dropped first when the envelope exceeds
// the --max-output budget.
const (
	fieldValueJSON        = "value.json"
	fieldValuesJSON       = "values[].json"
	fieldStdout           = "stdout"
	fieldStderr           = "stderr"
	fieldValueRepr        = "value.repr"
	fieldValuesRepr       = "values[].repr"
	fieldValueErrMessage  = "value.err.message"
	fieldValuesErrMessage = "values[].err.message"
	fieldErrorMsg         = "error.message"
	fieldErrorSug         = "error.suggestion"
	fieldStack            = "error.stack"
	fieldMeta             = "meta"
	fieldEnvelope         = "envelope"

	truncMarker         = "...(+%d bytes, truncated by --max-output)"
	compactMessage      = "diagnostic shortened by --max-output"
	maxStackFrames      = 20
	compactMessageBytes = 64
)

// Envelope is the single JSON object replai prints for every evaluation.
// Struct field order fixes the JSON key order per spec §7.
type Envelope struct {
	OK              bool                  `json:"ok"`
	Error           *Error                `json:"error,omitempty"`
	Value           *evalrt.ReplaiValue   `json:"value,omitempty"`
	Values          []*evalrt.ReplaiValue `json:"values,omitempty"`
	Stdout          string                `json:"stdout"`
	Stderr          string                `json:"stderr"`
	Defined         []string              `json:"defined"`
	AutoImports     []string              `json:"auto_imports,omitempty"`
	DurationMS      int64                 `json:"duration_ms"`
	Truncated       bool                  `json:"truncated"`
	TruncatedFields []string              `json:"truncated_fields,omitempty"`

	// DefinedTypes carries the child-reported variable types for session
	// persistence; it is not part of the printed envelope.
	DefinedTypes []*evalrt.ReplaiDefined `json:"-"`
	// FinalImports carries the generated import block for session
	// persistence; it is not part of the printed envelope.
	FinalImports []*parse.Import `json:"-"`
}

// Error describes why an evaluation failed, with enough context for the
// caller to take the next step.
type Error struct {
	Kind       string    `json:"kind"`
	Message    string    `json:"message"`
	Position   *Position `json:"position,omitempty"`
	Suggestion string    `json:"suggestion,omitempty"`
	Stack      []string  `json:"stack,omitempty"`
}

// Position locates an error inside the user snippet.
type Position struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

// New returns an envelope with non-nil slices so JSON output always carries
// the fixed key set.
func New() *Envelope {
	return &Envelope{Defined: []string{}}
}

// NewError builds a failure envelope.
func NewError(kind, message string) *Envelope {
	e := New()
	e.Error = &Error{Kind: kind, Message: message}
	return e
}

// Marshal renders an evaluation as compact JSON. A positive budget must be
// at least MinOutputBytes. Trimming changes the response, not the evaluation.
func (e *Envelope) Marshal(maxOutput int) []byte {
	data, err := json.Marshal(e)
	if err == nil && (maxOutput <= 0 || len(data) <= maxOutput) {
		return data
	}

	if err == nil {
		trimmed := e.cloneForTrimming()
		if dropValueJSON(trimmed) {
			if data := withinBudget(trimmed, maxOutput); data != nil {
				return data
			}
		}
		for _, keep := range []int{maxOutput / 4, 0} {
			frames := maxStackFrames
			if keep == 0 {
				frames = 0
			}
			steps := []func(*Envelope) bool{
				func(e *Envelope) bool { return trimStdout(e, keep) },
				func(e *Envelope) bool { return trimStderr(e, keep) },
				func(e *Envelope) bool { return trimRepr(e, keep) },
				func(e *Envelope) bool { return trimValueErrorMessages(e, keep) },
				func(e *Envelope) bool { return trimErrorMessage(e, keep) },
				func(e *Envelope) bool { return trimErrorSuggestion(e, keep) },
				func(e *Envelope) bool { return trimStack(e, frames) },
			}
			for _, step := range steps {
				if step(trimmed) {
					if data := withinBudget(trimmed, maxOutput); data != nil {
						return data
					}
				}
			}
		}
	}

	fields := append([]string{fieldEnvelope}, e.TruncatedFields...)
	return marshalCompact(e.OK, e.Error, fields, maxOutput)
}

func withinBudget(e *Envelope, maxOutput int) []byte {
	data, err := json.Marshal(e)
	if err == nil && len(data) <= maxOutput {
		return data
	}
	return nil
}

// MarshalRaw preserves the result of a meta command when its payload cannot
// fit in the JSON body budget.
func MarshalRaw(data []byte, maxOutput int) []byte {
	if maxOutput <= 0 || len(data) <= maxOutput {
		return data
	}
	var result struct {
		OK    bool   `json:"ok"`
		Error *Error `json:"error"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		result.Error = &Error{Kind: KindInternal, Message: "could not read meta response"}
	}
	return marshalCompact(result.OK, result.Error, []string{fieldMeta}, maxOutput)
}

func marshalCompact(ok bool, diagnostic *Error, fields []string, maxOutput int) []byte {
	out := &struct {
		OK              bool     `json:"ok"`
		Error           *Error   `json:"error,omitempty"`
		Truncated       bool     `json:"truncated"`
		TruncatedFields []string `json:"truncated_fields"`
	}{OK: ok, Truncated: true, TruncatedFields: fields}
	if !ok {
		out.Error = &Error{Kind: KindInternal, Message: compactMessage}
		if diagnostic != nil {
			out.Error.Kind = diagnostic.Kind
			if diagnostic.Message != "" {
				out.Error.Message = bytePrefix(diagnostic.Message, compactMessageBytes)
			}
		}
	}
	data, _ := json.Marshal(out)
	if out.Error != nil && maxOutput > 0 && len(data) > maxOutput {
		out.Error.Message = bytePrefix(out.Error.Message, compactMessageBytes/4)
		data, _ = json.Marshal(out)
	}
	return data
}

func (e *Envelope) cloneForTrimming() *Envelope {
	out := *e
	out.TruncatedFields = slices.Clone(e.TruncatedFields)
	if e.Error != nil {
		diagnostic := *e.Error
		out.Error = &diagnostic
	}
	out.Value = cloneValue(e.Value)
	if len(e.Values) != 0 {
		out.Values = make([]*evalrt.ReplaiValue, len(e.Values))
		for i, v := range e.Values {
			out.Values[i] = cloneValue(v)
		}
	}
	return &out
}

func cloneValue(value *evalrt.ReplaiValue) *evalrt.ReplaiValue {
	if value == nil {
		return nil
	}
	out := *value
	if value.Err != nil {
		returnedError := *value.Err
		out.Err = &returnedError
	}
	return &out
}

func (e *Envelope) allValues() []*evalrt.ReplaiValue {
	if e.Value != nil {
		return []*evalrt.ReplaiValue{e.Value}
	}
	return e.Values
}

func (e *Envelope) markTruncated(field string) {
	e.Truncated = true
	for _, f := range e.TruncatedFields {
		if f == field {
			return
		}
	}
	e.TruncatedFields = append(e.TruncatedFields, field)
}

// MarkValueJSONTruncated records a size-based omission from the runner or
// from trimming the public response.
func (e *Envelope) MarkValueJSONTruncated() {
	if len(e.Values) > 0 {
		e.markTruncated(fieldValuesJSON)
		return
	}
	e.markTruncated(fieldValueJSON)
}

func dropValueJSON(e *Envelope) bool {
	changed := false
	for _, v := range e.allValues() {
		if v != nil && len(v.JSON) > 0 {
			v.JSON = nil
			changed = true
		}
	}
	if changed {
		e.MarkValueJSONTruncated()
	}
	return changed
}

func cutString(s string, keep int) (string, bool) {
	if len(s) <= keep {
		return s, false
	}
	if keep == 0 {
		return "", true
	}
	prefix := bytePrefix(s, keep)
	return prefix + fmt.Sprintf(truncMarker, len(s)-len(prefix)), true
}

func bytePrefix(s string, keep int) string {
	if len(s) <= keep {
		return s
	}
	for keep > 0 && !utf8.RuneStart(s[keep]) {
		keep--
	}
	return s[:keep]
}

func trimStdout(e *Envelope, keep int) bool {
	out, changed := cutString(e.Stdout, keep)
	if changed {
		e.Stdout = out
		e.markTruncated(fieldStdout)
	}
	return changed
}

func trimStderr(e *Envelope, keep int) bool {
	out, changed := cutString(e.Stderr, keep)
	if changed {
		e.Stderr = out
		e.markTruncated(fieldStderr)
	}
	return changed
}

func trimRepr(e *Envelope, keep int) bool {
	changed := false
	for _, v := range e.allValues() {
		if v == nil {
			continue
		}
		repr, c := cutString(v.Repr, keep)
		if c {
			v.Repr = repr
			changed = true
		}
	}
	if changed {
		if len(e.Values) > 0 {
			e.markTruncated(fieldValuesRepr)
		} else {
			e.markTruncated(fieldValueRepr)
		}
	}
	return changed
}

func trimValueErrorMessages(e *Envelope, keep int) bool {
	changed := false
	for _, value := range e.allValues() {
		if value == nil || value.Err == nil {
			continue
		}
		if message, shortened := cutString(value.Err.Message, keep); shortened {
			value.Err.Message = message
			changed = true
		}
	}
	if changed {
		if len(e.Values) > 0 {
			e.markTruncated(fieldValuesErrMessage)
		} else {
			e.markTruncated(fieldValueErrMessage)
		}
	}
	return changed
}

func trimErrorMessage(e *Envelope, keep int) bool {
	if e.Error == nil {
		return false
	}
	msg, changed := cutString(e.Error.Message, keep)
	if keep == 0 {
		msg = bytePrefix(e.Error.Message, compactMessageBytes/2)
		changed = msg != e.Error.Message
	}
	if changed {
		e.Error.Message = msg
		e.markTruncated(fieldErrorMsg)
	}
	return changed
}

func trimErrorSuggestion(e *Envelope, keep int) bool {
	if e.Error == nil {
		return false
	}
	suggestion, changed := cutString(e.Error.Suggestion, keep)
	if changed {
		e.Error.Suggestion = suggestion
		e.markTruncated(fieldErrorSug)
	}
	return changed
}

func trimStack(e *Envelope, maxFrames int) bool {
	if e.Error == nil || len(e.Error.Stack) <= maxFrames {
		return false
	}
	e.Error.Stack = e.Error.Stack[:maxFrames]
	e.markTruncated(fieldStack)
	return true
}
