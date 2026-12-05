// node --test src/lib/detect.test.ts
import assert from "node:assert/strict"
import { test } from "node:test"
import { detectText } from "./detect.ts"

const CASES: [string, string, string][] = [
  ["go", "go", 'package main\n\nimport "fmt"\n\nfunc main() {\n\tfmt.Println("hello")\n}\n'],
  ["go without a package line", "go", "func add(a, b int) int {\n\treturn a + b\n}\n"],
  ["python", "py", 'import sys\n\ndef greet(name: str) -> None:\n    """Say hello."""\n    print(f"Hello, {name}!")\n\nif __name__ == "__main__":\n    greet(sys.argv[1])\n'],
  ["python with a comment first", "py", "# Setup\n# then run\nimport os\nprint(os.getcwd())\n"],
  ["typescript", "ts", "export function add(a: number, b: number): number {\n  return a + b\n}\n"],
  ["typescript interface", "ts", 'import { Thing } from "./thing"\n\nexport interface Options {\n  retries: number\n}\n'],
  ["javascript", "js", "const add = (a, b) => a + b;\nexport default add;\n"],
  ["javascript function", "js", "function greet(name) {\n  console.log(\"Hi, \" + name)\n}\n"],
  ["rust", "rs", 'fn main() {\n    let x: u32 = 5;\n    println!("{}", x);\n}\n'],
  ["java", "java", "public class Hello {\n    public static void main(String[] args) {\n        System.out.println(\"Hi\");\n    }\n}\n"],
  ["c sharp", "cs", "using System;\n\nnamespace Linx\n{\n    class Program\n    {\n        static void Main(string[] args)\n        {\n            Console.WriteLine(\"Hi\");\n        }\n    }\n}\n"],
  ["c", "c", '#include <stdio.h>\n\nint main(void) {\n    printf("Hi\\n");\n    return 0;\n}\n'],
  ["c++", "cpp", '#include <iostream>\n\nint main() {\n    std::cout << "Hi" << std::endl;\n    return 0;\n}\n'],
  ["php", "php", "<?php\nfunction greet($name) {\n    echo \"Hi, $name\";\n}\n"],
  ["ruby", "rb", "class Greeter\n  def initialize(name)\n    @name = name\n  end\n\n  def greet\n    puts \"Hi, #{@name}\"\n  end\nend\n"],
  ["swift", "swift", "import Foundation\n\nfunc greet(name: String) -> String {\n    return \"Hi, \\(name)\"\n}\n"],
  ["kotlin", "kt", "fun main() {\n    val name: String = \"Ada\"\n    println(\"Hi, $name\")\n}\n"],
  ["sql", "sql", "SELECT id, name FROM users WHERE created_at > now() - interval '7 days' ORDER BY name;\n"],
  ["shell with a shebang", "sh", "#!/bin/bash\nset -euo pipefail\nfor f in *.log; do\n  echo \"$f\"\ndone\n"],
  ["shell without a shebang", "sh", "npm run build && npm test\ngit add -A\ngit commit -m \"release\"\n"],
  ["python by its shebang", "py", "#!/usr/bin/env python3\nimport sys\nprint(sys.argv)\n"],
  ["powershell", "ps1", "param(\n    [string]$Name\n)\nWrite-Host \"Hi, $Name\"\n"],
  ["css", "css", ":root {\n  --bg: #dfdedb;\n}\n\n.btn:hover {\n  color: blue;\n}\n"],
  ["scss", "scss", "$radius: 8px;\n\n.card {\n  border-radius: $radius;\n\n  &:hover {\n    color: red;\n  }\n}\n"],
  ["lua", "lua", "local function greet(name)\n    print(\"Hi, \" .. name)\nend\n"],
  ["perl", "pl", "use strict;\nuse warnings;\nmy $name = 'Ada';\nprint \"Hi, $name\\n\";\n"],
  ["json", "json", '{\n  "url": "https://example.org/a.jpg",\n  "size": "204800"\n}\n'],
  ["a json list", "json", '[\n  {"a": 1},\n  {"b": 2}\n]\n'],
  ["a json array of numbers", "json", "[1, 2, 3, 4]\n"],
  ["html", "html", "<!doctype html>\n<html lang=\"en\">\n<head><title>Hi</title></head>\n<body><p>Hello</p></body>\n</html>\n"],
  ["an html fragment", "html", "<div class=\"card\">\n  <p>Hello</p>\n</div>\n"],
  ["xml", "xml", '<?xml version="1.0" encoding="UTF-8"?>\n<note><to>You</to><from>Me</from></note>\n'],
  ["a diff", "diff", "--- a/main.go\n+++ b/main.go\n@@ -1,3 +1,4 @@\n package main\n+\nimport \"fmt\"\n"],
  ["yaml", "yaml", 'version: "3"\nservices:\n  web:\n    image: nginx:alpine\n    ports:\n      - "8080:80"\n'],
  ["yaml with a comment", "yaml", "# The service\nhost: example.org\nport: 8080\nverbose: true\n"],
  ["toml", "toml", '[package]\nname = "linx"\nversion = "0.1.0"\n'],
  ["ini", "ini", "[server]\nhost = example.org\nport = 8080\n\n[client]\nverbose = true\n"],
  ["csv", "csv", "name,size,expires\na.jpg,2048,3600\nb.png,4096,7200\nc.gif,512,1800\n"],
  ["a log", "log", "2026-12-05T10:00:00Z INF starting server\n2026-12-05T10:00:01Z WRN slow request\n2026-12-05T10:00:02Z ERR failed\n"],
  ["markdown", "md", "# Notes\n\nA paragraph with **bold** text and a [link](https://example.org).\n\n## Lists\n\n- one\n- two\n"],
  ["markdown with a fenced block", "md", `# Notes\n\nSome words.\n\n\`\`\`go\npackage main\n\nfunc main() {\n\tfmt.Println("x")\n}\n\`\`\`\n`],
  ["markdown with a title and sections", "md", "# Notes\n\nSome text.\n\n## Section\n\nMore.\n"],
  ["a to-do list", "txt", "TODO: call the bank, then fix the bike. Remember to buy milk and bread on the way home. The key is under the mat, next to the plant.\nDentist at 3:30 on Thursday.\n"],
  ["a note", "txt", "This is a plain note to myself about the meeting on Tuesday.\nWe agreed on the next steps and who does what.\nNothing else to add for now.\n"],
  ["minutes", "txt", "Minutes\n\nPresent: Ada, Grace, Alan.\nWe discussed the launch. Alan takes the docs. Grace owns the numbers.\nNext meeting in a week.\n"],
  ["one line", "txt", "hello there\n"],
  ["a timetable", "txt", "12:00 lunch\n13:30 standup\n15:00 review\n"],
  ["empty", "txt", "   \n\n"],
]

for (const [name, extension, text] of CASES) {
  test(`${name} reads as .${extension}`, () => {
    assert.equal(detectText(text).extension, extension)
  })
}

test("a long paste is told from its first lines", () => {
  const text = 'package main\n\nimport "fmt"\n\nfunc main() {\n\tfmt.Println("x")\n}\n' + "// padding\n".repeat(8000)
  assert.equal(detectText(text).extension, "go")
})

test("a JSON paste longer than the sample is still JSON", () => {
  const entries = Array.from({ length: 4000 }, (_, i) => `  "key${i}": "value ${i}"`).join(",\n")
  assert.equal(detectText("{\n" + entries + "\n}\n").extension, "json")
})

// A fenced block is split out of the prose before the words are read as Markdown's own. Without the
// split, the code inside the fence (here Python) would claim the whole paste from its own marks.
test("a page of words around a fenced block is Markdown, whatever the block says", () => {
  const text = '# Deploy notes\n\nThe steps are below.\n\n```python\nimport os\n\ndef main():\n    print(os.getcwd())\n```\n'
  assert.equal(detectText(text).extension, "md")
})

test("a fenced block on its own is read by its content, not as Markdown", () => {
  const text = '```python\nimport os\n\ndef main():\n    print(os.getcwd())\n```\n'
  assert.equal(detectText(text).extension, "py")
})

test("a name goes with every extension it gives", () => {
  for (const [, extension, text] of CASES) {
    const kind = detectText(text)
    assert.equal(kind.extension, extension)
    assert.ok(kind.name.length > 0, `no name for .${extension}`)
  }
})
