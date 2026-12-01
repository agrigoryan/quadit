package importer

import "testing"

func TestJiraMarkdown(t *testing.T) {
	cases := []struct{ name, wiki, want string }{
		{"headings", "h1. Goal\nh3. Steps", "# Goal\n### Steps"},
		{"bold and italic", "a *returning* customer, in _one_ click", "a **returning** customer, in *one* click"},
		{"marks inside words are left", "snake_case_name and 2*3*4", "snake_case_name and 2*3*4"},
		{"bullets and numbers, nested", "* card\n** last four\n# first\n## then", "- card\n  - last four\n1. first\n  1. then"},
		{"links", "See [the spec|https://example.com/spec] or [https://example.com]", "See [the spec](https://example.com/spec) or <https://example.com>"},
		{"monospace", "run {{make test}}", "run `make test`"},
		{"monospace is kept as it is", "run {{cp *old* _new_ [a|b]}} then *go*", "run `cp *old* _new_ [a|b]` then **go**"},
		{"code is kept as it is", "{code:js}\nconst a = *b*;\n* not a bullet\n{code}\nafter", "```js\nconst a = *b*;\n* not a bullet\n```\nafter"},
		{"noformat, closed on its last line", "{noformat}\nh1. raw{noformat}", "```\nh1. raw\n```"},
		{"text after a closing tag is kept", "{code}make{code} then *restart*", "```\nmake\n```\nthen **restart**"},
		{"the rest is text", "{color:red}red{color} and ||a||b||", "{color:red}red{color} and ||a||b||"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jiraMarkdown(tc.wiki); got != tc.want {
				t.Fatalf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
