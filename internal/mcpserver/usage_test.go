package mcpserver

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nlink-jp/mcptool"
)

// The manual and the server say the same thing: every tool, argument, listed
// value, answer field and error code of one is in the other.
func TestUsageMatchesTheServer(t *testing.T) {
	tools := newFixture(t).server(t).Tools()
	if len(tools) != 4 {
		t.Fatalf("%d tools, want the 4 of ADR-0006", len(tools))
	}
	named := func(what, word string) {
		if !strings.Contains(usageMarkdown, "`"+word+"`") {
			t.Errorf("%s: the manual does not name %q", what, word)
		}
	}
	for _, tl := range tools {
		named("tools", tl.Name)
		var sch struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(tl.InputSchema, &sch); err != nil {
			t.Fatal(err)
		}
		for name, p := range sch.Properties {
			for _, v := range append([]string{name}, p.Enum...) {
				named(tl.Name, v)
			}
		}
	}
	var fields func(t reflect.Type)
	fields = func(t reflect.Type) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct {
			return
		}
		for i := range t.NumField() {
			f := t.Field(i)
			if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name != "" {
				named(t.Name(), name)
			}
			fields(f.Type)
		}
	}
	for _, v := range []any{nowAnswer{}, reportAnswer{}, timelineAnswer{}} {
		fields(reflect.TypeOf(v))
	}

	codes := map[string]bool{mcptool.CodeInvalidArguments: true, mcptool.CodeInternal: true,
		CodeNoData: true, CodeStoreUnreadable: true, CodeConfigInvalid: true, CodeRangeTooLarge: true}
	_, table, ok := strings.Cut(usageMarkdown, "| `code` |")
	if !ok {
		t.Fatal("the manual has no error table")
	}
	for _, line := range strings.Split(table, "\n") {
		if cell, ok := strings.CutPrefix(line, "| `"); ok {
			code, _, _ := strings.Cut(cell, "`")
			if !codes[code] {
				t.Errorf("the table lists %q, which no tool answers", code)
			}
			delete(codes, code)
		}
	}
	for code := range codes {
		t.Errorf("the table has no row for %q", code)
	}
}

// get_usage reads as "get the time of use". Its description says otherwise
// first.
func TestGetUsageSaysWhatItIsNot(t *testing.T) {
	for _, tl := range newFixture(t).server(t).Tools() {
		if tl.Name == "get_usage" {
			first, _, _ := strings.Cut(tl.Description, ". ")
			if !strings.Contains(first, "manual") || !strings.Contains(first, "not the time spent") || !strings.Contains(first, "get_now") {
				t.Errorf("first sentence: %q", first)
			}
		}
	}
}
