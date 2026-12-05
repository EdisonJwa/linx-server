package pastetype

import (
	"testing"
)

func TestDetectPasteExtension(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{"empty", "", "txt"},
		{"blank", "  \n\t\n", "txt"},
		{"a byte-order mark is not text", "\ufeff{}}", "txt"},

		{"json object", `{"name": "linx", "n": [1, 2]}`, "json"},
		{"json array", "[1, 2, 3]", "json"},
		{"json with leading blank lines", "\n\n  {\"a\": true}", "json"},
		{"a bare number is not a document", "42", "txt"},
		{"a quoted word is not a document", `"hello"`, "txt"},
		{"broken json", `{"a": true,}`, "txt"},

		{"html doctype", "<!DOCTYPE html>\n<html><body>Hi</body></html>", "html"},
		{"html with a comment first", "<!-- built by hand -->\n<div class=\"a\">x</div>", "html"},
		{"html fragment", "<p>One paragraph.</p>", "html"},
		{"xml declaration", "<?xml version=\"1.0\"?>\n<note><to>You</to></note>", "xml"},
		{"a custom root that closes", "<config><debug/>done</config>", "xml"},
		{"an unclosed tag is not markup", "<3 you", "txt"},
		{"an angle bracket in prose", "x < y and y > z", "txt"},

		{"shell shebang", "#!/bin/sh\necho hi\n", "sh"},
		{"bash shebang", "#!/usr/bin/env bash\nls\n", "sh"},
		{"python via env", "#!/usr/bin/env python3\nprint(1)\n", "py"},
		{"python with a version in its path", "#!/usr/bin/python3.12\nprint(1)\n", "py"},
		{"env with a flag", "#!/usr/bin/env -S node --harmony\nconsole.log(1)\n", "js"},
		{"ruby", "#!/usr/bin/ruby\nputs 1\n", "rb"},
		{"perl", "#!/usr/bin/perl\nprint 1;\n", "pl"},
		{"php", "#!/usr/bin/php\n<?php echo 1;\n", "php"},
		{"an unknown interpreter is a shell script", "#!/usr/bin/somethingelse\n", "sh"},

		{"a log with an iso timestamp", "2026-12-05 01:02:03 INFO started\n2026-12-05 01:02:04 INFO done\n", "log"},
		{"a log in syslog style", "Dec  5 01:02:03 host sshd[1]: Accepted\nDec  5 01:02:04 host sshd[1]: Bye\n", "log"},
		{"a bracketed timestamp", "[2026-12-05T01:02:03Z] GET / 200\n[2026-12-05T01:02:04Z] GET /a 200\n", "log"},

		{"env file", "DATABASE_URL=postgres://x\nexport PORT=8080\n", "env"},
		{"two assignments", "A=1\nB=2\n", "env"},
		{"one assignment is not a file", "A=1\nnothing else\n", "txt"},

		{"yaml with nesting", "server:\n  port: 8080\n  host: localhost\n", "yaml"},
		{"yaml list", "items:\n  - one\n  - two\n", "yaml"},
		{"yaml document marker", "---\ntitle: Notes\n", "yaml"},

		{"ini", "[server]\nbind = 127.0.0.1:8080\nport = 8080\n", "ini"},
		{"properties", "maxsize = 4294967296\nnologs = false\n", "ini"},
		{"python is not a config", "x = 1\ny = foo(x)\n", "txt"},

		{"csv with a header", "name,size\nreport.pdf,1024\nphoto.jpg,2048\n", "csv"},
		{"csv quoted", `id,text` + "\n" + `1,"a, b"` + "\n", "csv"},
		{"csv semicolons", "a;b\n1;2\n3;4\n5;6\n", "csv"},
		{"tsv", "a\tb\n1\t2\n3\t4\n5\t6\n", "csv"},
		{"a sentence with commas", "Hello, world. How are you, friend?\n", "txt"},
		{"two lines of prose with commas", "One, two, three.\nFour, five, six.\n", "txt"},
		{"a single column is not a table", "a\nb\nc\n", "txt"},

		{"markdown heading", "# Notes\n\nSome text.\n", "md"},
		{"markdown setext-free lists", "- one\n- two\n- three\n", "md"},
		{"markdown ordered list", "1. first\n2. second\n", "md"},
		{"markdown link and emphasis", "See [the docs](https://example.com) for **more**.\n", "md"},
		{"markdown fenced code", "Example:\n\n```go\nfmt.Println(1)\n```\n", "md"},
		{"markdown table", "| a | b |\n|---|---|\n| 1 | 2 |\n", "md"},
		{"markdown blockquote and rule", "> quoted\n\n---\n\nafter\n", "md"},
		{"one bullet is not markdown", "- just one line\n", "txt"},
		{"prose", "This is my test content\nsecond line\n", "txt"},
		{"a hash line alone in prose", "# TODO later\nthen plain words that follow\n", "md"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Extension(tc.content); got != tc.want {
				t.Errorf("Extension() = %q, want %q", got, tc.want)
			}
		})
	}
}
