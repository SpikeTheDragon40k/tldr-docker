package pages

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	src := "# tar\n\n> Archiving utility.\n> More information: <https://example.com/tar>.\n\n" +
		"- Create an `archive`:\n\n`tar cf {{target.tar}} {{file}}`\n\n" +
		"`orphan command`\n"
	p := Parse([]byte(src))
	if p.Title != "tar" {
		t.Errorf("title = %q", p.Title)
	}
	if len(p.Description) != 2 || p.Summary() != "Archiving utility." {
		t.Errorf("description = %#v", p.Description)
	}
	if p.MoreInfo != "https://example.com/tar" {
		t.Errorf("more info = %q", p.MoreInfo)
	}
	if len(p.Examples) != 2 {
		t.Fatalf("examples = %d, want 2", len(p.Examples))
	}
	ex := p.Examples[0]
	wantDesc := []Inline{{Text, "Create an "}, {Code, "archive"}}
	if !reflect.DeepEqual(ex.Description, wantDesc) {
		t.Errorf("example description = %#v", ex.Description)
	}
	if ex.Raw != "tar cf {{target.tar}} {{file}}" {
		t.Errorf("raw = %q", ex.Raw)
	}
	if p.Examples[1].Raw != "orphan command" || p.Examples[1].Description != nil {
		t.Errorf("orphan example = %#v", p.Examples[1])
	}
}

func TestParseCRLF(t *testing.T) {
	p := Parse([]byte("# ls\r\n\r\n> List.\r\n\r\n- Do:\r\n\r\n`ls -l`\r\n"))
	if p.Title != "ls" || p.Summary() != "List." || len(p.Examples) != 1 || p.Examples[0].Raw != "ls -l" {
		t.Errorf("CRLF page parsed as %#v", p)
	}
}

func TestParseCommand(t *testing.T) {
	tests := []struct {
		in   string
		want []Token
	}{
		{"ls", []Token{{"ls", false}}},
		{"cp {{a}} {{b}}", []Token{{"cp ", false}, {"a", true}, {" ", false}, {"b", true}}},
		{`echo \{\{x\}\}`, []Token{{"echo {{x}}", false}}},
		{"f {{a}}}", []Token{{"f ", false}, {"a}", true}}},
		{"awk '{{{print $1}}}'", []Token{{"awk '", false}, {"{print $1}", true}, {"'", false}}},
		{"unclosed {{oops", []Token{{"unclosed {{oops", false}}},
		{"{{[-v|--verbose]}}", []Token{{"[-v|--verbose]", true}}},
	}
	for _, tt := range tests {
		if got := ParseCommand(tt.in); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ParseCommand(%q) = %#v, want %#v", tt.in, got, tt.want)
		}
	}
}

func TestParseInline(t *testing.T) {
	got := ParseInline("see `ls`, <https://a.b/c> and <javascript:x> or <b>")
	want := []Inline{
		{Text, "see "}, {Code, "ls"}, {Text, ", "}, {Link, "https://a.b/c"},
		{Text, " and <javascript:x> or <b>"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v", got)
	}
}

func TestSanitize(t *testing.T) {
	tests := map[string]string{
		"plain":                "plain",
		"a\x1b[31mred":         "a[31mred",
		"title\x1b]0;x\x07":    "title]0;x",
		"tab\there":            "tab here",
		"bidi\u202eevil\u202c": "bidievil",
		"c1\u009bcsi":          "c1csi",
		"bad\xff\x9butf8":      "bad\uFFFDutf8",
		"del\x7f":              "del",
		"emoji 🎉 and 日本語":      "emoji 🎉 and 日本語",
		"newline\nkept? no":    "newlinekept? no",
	}
	for in, want := range tests {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SanitizeText("a\x1b\r\nb"); got != "a\nb" {
		t.Errorf("SanitizeText = %q", got)
	}
}

func TestParseSanitizes(t *testing.T) {
	p := Parse([]byte("# x\x1b[2J\n\n> d\x1b]52;c;AAAA\x07\n\n- e:\n\n`rm \x1b[1A{{f}}`\n"))
	all := p.Title + PlainInline(p.Description[0]) + p.Examples[0].Raw
	if strings.ContainsAny(all, "\x1b\x07") {
		t.Errorf("control characters survived parsing: %q", all)
	}
}
