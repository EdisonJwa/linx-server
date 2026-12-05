// What a pasted text reads as, for its file extension. highlight.js's own auto-detect picks a
// highlighter, not a kind: on short texts it calls a to-do list C# and a note Less. So the kind is
// decided by things a text either has or lacks, in this order: what it parses as or announces on its
// first line (JSON, markup, a shebang, a diff), what it is laid out as (Markdown), the words and
// marks a language is written with, a config file or a table, and only then highlight.js, held to a
// clear win.
//
// Relative imports only: this file runs as it is under `node --test src/lib/detect.test.ts`.
import hljs from "highlight.js/lib/common"

export type TextKind = { extension: string; name: string }

export const PLAIN: TextKind = { extension: "txt", name: "plain text" }
export const MARKDOWN: TextKind = { extension: "md", name: "Markdown" }

/** The first lines are enough to tell, and keep a large paste from being read twice. */
const SAMPLE = 16 * 1024

const line = (source: string) => new RegExp(source, "m")

/** A mark only that language is written with. */
const STRONG = 3

type Fingerprint = { kind: TextKind; strong: RegExp[]; weak: RegExp[] }

const SHELL: TextKind = { extension: "sh", name: "Shell" }
const C: TextKind = { extension: "c", name: "C" }
const CPP: TextKind = { extension: "cpp", name: "C++" }

/** The commands a shell line is most often written with (in lower case: a sentence does not open with them). */
const COMMAND = "(export|cd|sudo|apt(-get)?|npm|npx|pnpm|yarn|git|docker|docker-compose|kubectl|curl|wget|make|mkdir|cp|mv|rm|ls|echo|chmod|chown|systemctl|pip3?|cargo|go|python3?|brew|cat|ln|tar|ssh|scp|rsync|sed|awk|grep|find|xargs|tee|touch|source|exit|nohup|crontab)"

/** A language that is another with more to it: the wider one wins whenever one of its own marks is there. */
const HOLDS: Map<string, string> = new Map([
  ["js", "ts"],
  ["css", "scss"],
  ["c", "cpp"],
])

const FINGERPRINTS: Fingerprint[] = [
  {
    kind: { extension: "go", name: "Go" },
    strong: [line("^\\s*package [\\w./]+\\s*$"), /\bfunc (\([^)]*\) )?\w+\(/, /:=/],
    weak: [line("^\\s*import \\("), /\bfmt\.\w+/, /\berr != nil\b/, /\b(struct|interface) \{/, /\brange \w+/, /\bnil\b/],
  },
  {
    kind: { extension: "py", name: "Python" },
    strong: [line("^\\s*def \\w+\\(.*\\)( -> [^:]+)?:\\s*$"), line("^\\s*class \\w+(\\(.*\\))?\\s*:\\s*$"), /__name__ == ["']__main__["']/, line("^\\s*(import [\\w.]+( as \\w+)?|from [\\w.]+ import [\\w., ]+)\\s*$")],
    weak: [/\bprint\(/, /\bself\./, /\blambda\b/, /\b(None|True|False)\b/, /f"[^"]*\{/, /\bopen\(/, /@\w+\n\s*(def|class) /],
  },
  {
    kind: { extension: "ts", name: "TypeScript" },
    strong: [/:\s*(string|number|boolean|void|never|unknown)\b/, /\binterface \w+ ?\{?/, /\bimport \{[^}]+\} from ["']/, /\bas const\b/, /\bimplements \b/, /\b(enum|type|declare) \w+/],
    weak: [line("^\\s*(const|let|var) \\w+( ?=| ?:( |$))"), /=>/, /\bconsole\.(log|error|warn)\(/, /\bfunction \w*\(/, /\bexport /, /\bdocument\.|\bwindow\./],
  },
  {
    kind: { extension: "js", name: "JavaScript" },
    strong: [/=>/, line("^\\s*(const|let|var) \\w+ = (\\(|\\{|\\[|async |function|new |await )"), line("^\\s*(export (default|const|function|class|async)|module\\.exports)"), /\bconsole\.(log|error|warn)\(/, line("^[ \t]*(async )?function \\w*\\(")],
    weak: [/\bdocument\.|\bwindow\./, /\brequire\(["']/, line(";$"), /\bnull\b|\bundefined\b/, /\bnew (Promise|Map|Set|Date|Error)\(/],
  },
  {
    kind: { extension: "rs", name: "Rust" },
    strong: [/\bfn \w+ ?(<[^>]*> )?\(/, /\blet mut \w+/, /\bprintln!\(/, /\bimpl(<[^>]*>)? (\w+ )?for |\bimpl \w+ ?\{/, /\buse (std|crate)::/],
    weak: [/\bpub fn\b/, /\bmatch \w+ ?\{/, /&mut\b/, /\b(Ok|Err|Some|None)\(/, /\} -> \w+| -> \w+;/, /::\w+/],
  },
  {
    kind: { extension: "java", name: "Java" },
    strong: [/\bpublic (static )?(class|interface|enum) \w+/, /System\.out\.print/, /\bimport java\.[\w.]+;/, /\bprivate (static )?(final )?[\w<>[\]]+ \w+ ?[;=]/],
    weak: [/\b@\w+/, /\bnew \w+\(/, /\bString\[\] \w+/, /\b(public|protected) (void|static|final)\b/, /\bthrows \w+/],
  },
  {
    kind: { extension: "cs", name: "C#" },
    strong: [/\busing [\w.]+;/, /\bnamespace [\w.]+/, /\bConsole\.(Write|Read)\w*\(/, /\bpublic (partial )?(class|interface|record) \w+/],
    weak: [/\bstring\?? \w+ ?[=;)]/, /\bvar \w+ =/, /\bprivate (readonly )?/, /\bIEnumerable</, /\b=> ?\{?/, /\bpublic (void|async|static) \w+/],
  },
  {
    kind: C,
    strong: [/#include <[\w./]+\.h>/, /\bint main ?\(/, /\btypedef \w+/],
    weak: [/\bprintf\(/, /\bstruct \w+ ?\{/, /\bmalloc\(/, /\bsizeof\(/, /\b(NULL|EOF)\b/, /\bunsigned (int|char|long)\b/, /\bchar \*?\w+\[/, /\bstatic \w+ \w+\(/],
  },
  {
    kind: CPP,
    strong: [/\bstd::/, /\bnamespace \w+ ?\{/, /\bcout ?<</, /\btemplate ?</],
    weak: [/#include <[\w./]+>$/, /\bclass \w+ ?(: public [\w, ]+)? ?\{/, /\bauto \w+ =/, /\bendl\b/, /\bprivate:|\bpublic:/, /\bvirtual\b/, /\bnullptr\b/, /\bconstexpr\b/],
  },
  {
    kind: { extension: "php", name: "PHP" },
    strong: [/<\?php/, /\$\w+ -> \w+\(/, /\bfunction \w+\( ?\$?\w*.*\)( ?: ?\w+)? ?\{/],
    weak: [/\becho ["'$]/, /\$\w+\[/, /\becho\b.*;/, /\b(array|isset|foreach) ?\(?\$/, /\b<?=/],
  },
  {
    kind: { extension: "rb", name: "Ruby" },
    strong: [line("^\\s*def (self\\.)?[\\w?!]+( ?=)? ?(\\([^)]*\\))? ?$"), /do ?\|[\w, ]*\|/, /\battr_(accessor|reader|writer) ?:/, line("\\bend\\s*$")],
    weak: [/\bputs ["']/, /\brequire ["']/, /:\w+ => /, line("^\\s*(class|module) \\w+$"), /\belsif\b/, /&:[\w?]+/, /#\{[^}]+\}/],
  },
  {
    kind: { extension: "swift", name: "Swift" },
    strong: [/\bfunc \w+\([^)]*\)( -> [\w?]+)? ?\{/, /\bimport (Foundation|UIKit|SwiftUI|Combine)\b/, /\b(let|var) \w+: [\w?<>]+ = /, /\bguard \w+ else ?\{/],
    weak: [/\bprint\(/, /\b@State\b|\b@Published\b/, /\bself\.\w+/, /\bcase \.\w+/, /\btry\?|try!/, /\binit\(/],
  },
  {
    kind: { extension: "kt", name: "Kotlin" },
    strong: [/\bfun \w+ ?\(/, /\bval \w+: [\w<>?, ]+ = /, /\bdata class \w+/, /\bimport kotlin\./],
    weak: [/\bprintln\(/, /\bvar \w+: /, /\bwhen ?\(/, /\?: /, /\belif\b/, /\bobject \w+ ?[:{]/, /\boverride fun /],
  },
  {
    kind: { extension: "sql", name: "SQL" },
    strong: [/\bSELECT .+ FROM\b/i, /\bINSERT INTO \w+/i, /\bUPDATE \w+ SET\b/i, /\bCREATE (TABLE|INDEX|VIEW|DATABASE|OR REPLACE)/i, /\bDELETE FROM \w+/i, /\bALTER TABLE \w+/i],
    weak: [/\b(WHERE|JOIN|GROUP BY|ORDER BY|HAVING|ON CONFLICT)\b/i, /;\s*$/, /\bVALUES ?\(/i, /\b(PRIMARY KEY|FOREIGN KEY|NOT NULL)\b/i],
  },
  {
    kind: SHELL,
    strong: [
      line("^\\s*#! ?/(usr/)?bin/(ba|z|da|k|a)?sh\\b"),
      line("\\bif \\[\\[?"), line("\\bthen;?\\s*$"), line("\\bfi\\s*$"), line("\\besac\\s*$"), line("\\bdone\\s*$"),
      line("\\bfor \\w+ in .*; do\\b"), line("\\bcase \\w+ in\\b"),
      // two commands one after the other, or a command in a chain
      line("^\\s*" + COMMAND + "\\b[^\\n]*\\n\\s*" + COMMAND + "\\b"),
      line("^\\s*" + COMMAND + "\\b.*(&&|\\|\\|)"),
    ],
    weak: [
      /\$\{?[A-Za-z_]\w*\}?/, line("^\\s*" + COMMAND + "\\b"), /&&|\|\|/, /2>&1|\/dev\/(null|zero)/,
      line("^\\s*(set -[euxo]|alias \\w+=|readonly \\w+=)"), /[A-Za-z_]\w*=["'][^"']*["']/,
    ],
  },
  {
    kind: { extension: "ps1", name: "PowerShell" },
    strong: [/\bWrite-(Host|Output|Error) /, /\bparam ?\(\s*\[?[\w.]*\]?\s*\$\w+/],
    weak: [/\$\w+\s*=\s*/, line("^[\\w.-]+ -[\\w]+ "), /\b(Foreach-Object|Where-Object|Select-String|Get-ChildItem|Set-Location)\b/, /\b(try|catch) ?\{/, /-\w+ -\w+ /],
  },
  {
    kind: { extension: "css", name: "CSS" },
    strong: [/[.#]?[\w-]+( ?[>~+,] ?[.#]?[\w-]+)* ?\{[^{}]*[a-z-]+ ?: ?[^;{}]+;/, line("^\\s*@(media|import|keyframes|font-face|supports|charset|layer)\\b"), line("^\\s*:root\\b")],
    weak: [line("^\\s*[.#][\\w-]+( ?[>~+,] ?[.#]?[\\w-]+)* ?[,{] ?$"), line("^\\s*[a-z-]+ ?: ?[^;{}]+; ?$"), /!important/, /rgba?\(|#[0-9a-f]{3,8}\b/i, /url\(/],
  },
  {
    kind: { extension: "scss", name: "SCSS" },
    strong: [line("^\\s*@(use|forward|mixin|include|extend|function|return)\\b"), /\$[\w-]+ ?: /, /@mixin [\w-]+ ?\(/, /@if |@else/],
    weak: [/\$[\w-]+\b/, /&:[a-z-]+|&__[\w-]+|&_?[\w-]+ ?\{/, /@each|@for|@while/, /darken\(|lighten\(|map\.get\(/],
  },
  {
    kind: { extension: "graphql", name: "GraphQL" },
    strong: [/\b(query|mutation|subscription) ?\w* ?\([^)]*\) ?\{/, /\btype \w+ ?\{/, /\bfragment \w+ on \w+/],
    weak: [/^\s*\w+: ?[\w![\]]+ ?$/m, /\bschema ?\{/, /\binterface \w+ ?\{/, /\benum \w+ ?\{/],
  },
  {
    kind: { extension: "lua", name: "Lua" },
    strong: [/\blocal function \w+ ?\(/, /\bfunction \w+[.:]\w+ ?\(/, line("\\bend\\b")],
    weak: [/\blocal \w+ = /, /\bnil\b/, /\bthen\b/, /~=/, /#\w+/, /\.\. ?["\w]/, /\belseif\b/],
  },
  {
    kind: { extension: "pl", name: "Perl" },
    strong: [/\buse (strict|warnings);/, /\bmy @?\w+ ?=/, /\$\w+[;\s)]/],
    weak: [line("^\\s*sub \\w+ ?{"), /=>/, /;\s*$/, /print "[^"]*\\n";/, /@\w+|\bforeach\b|\bunless\b/],
  },
]

/** The extension of a highlight.js language, for the last resort. */
const HIGHLIGHT_ID: Record<string, string> = {
  go: "go", py: "python", ts: "typescript", js: "javascript", rs: "rust", java: "java", cs: "csharp", c: "c", cpp: "cpp", php: "php", rb: "ruby",
  swift: "swift", kt: "kotlin", sql: "sql", sh: "bash", css: "css", scss: "scss", graphql: "graphql", lua: "lua", pl: "perl",
}

export function detectText(text: string): TextKind {
  const sample = text.length > SAMPLE ? text.slice(0, SAMPLE) : text
  if (!sample.trim()) return PLAIN

  const announced = structural(sample)
  if (announced) return announced

  const { prose, code } = splitFences(sample)
  const fenced = code.trim() !== ""
  const words = prose.replace(/(`{3,}|~{3,})[^\n]*/g, "").trim()

  // only a fenced block: the text inside is the text
  if (fenced && words === "") return byFingerprint(code) ?? byHighlight(code) ?? PLAIN
  // words around a code block: a page of Markdown
  if (fenced) return MARKDOWN

  const laidOut = markdownMarks(prose)
  if (opensWithHeading(prose) && laidOut >= 4) return MARKDOWN

  const kind = byFingerprint(sample)
  if (kind) return kind

  const shaped = configOrTable(sample)
  if (shaped) return shaped

  // two headings over prose, or a page that opens with one and has another of its marks
  const headings = (prose.match(/^\s{0,3}#{1,6} \S.*$/gm) ?? []).length
  if (laidOut >= 3 || (laidOut >= 2 && opensWithHeading(prose)) || headings >= 2) return MARKDOWN

  return byHighlight(sample) ?? PLAIN
}

/** What a text either parses as or announces on its first line. */
function structural(text: string): TextKind | null {
  const head = text.trimStart()
  const lines = head.split(/\r?\n/).filter((l) => l.trim() !== "")

  if (/^[{[]/.test(head)) {
    try {
      JSON.parse(text)
      return { extension: "json", name: "JSON" }
    } catch {
      // a paste longer than the sample never parses whole: its lines still read as JSON
      const pairs = lines.filter((l) => /^[\s[{,]*"[\w.-]+" ?: ?/.test(l)).length
      if (lines.length > 1 && pairs >= lines.length / 2) return { extension: "json", name: "JSON" }
    }
  }
  if (/^<\?xml[\s>]/i.test(head)) return { extension: "xml", name: "XML" }
  if (/^<!doctype html/i.test(head) || /^<html[\s>]/i.test(head)) return { extension: "html", name: "HTML" }
  if (/^<[a-z][\w-]*[\s>/]/i.test(head)) {
    const tagged = lines.filter((l) => /<\/?[a-zA-Z][\w:-]*(\s[^<>]*)?>/.test(l)).length
    if (tagged >= lines.length * 0.6) return { extension: "html", name: "HTML" }
  }

  if (/^#!\//.test(head)) {
    const first = head.split(/\r?\n/, 1)[0]
    const interpreter: [RegExp, TextKind][] = [
      [/(ba|z|da|k|a)?sh\b/, SHELL],
      [/python/, { extension: "py", name: "Python" }],
      [/\bnode\b/, { extension: "js", name: "JavaScript" }],
      [/perl/, { extension: "pl", name: "Perl" }],
      [/ruby/, { extension: "rb", name: "Ruby" }],
      [/php/, { extension: "php", name: "PHP" }],
      [/\b(pwsh|powershell)\b/, { extension: "ps1", name: "PowerShell" }],
    ]
    const told = interpreter.find(([re]) => re.test(first))
    return told ? told[1] : PLAIN
  }

  if (/^@@ -\d+(,\d+)? \+\d+(,\d+)? @@/m.test(text) || (/^--- [ab]\//m.test(text) && /^\+\+\+ [ab]\//m.test(text))) {
    return { extension: "diff", name: "a diff" }
  }
  return null
}

/** Fenced code apart from the words around it. */
function splitFences(text: string) {
  const code: string[] = []
  // group 3 is the opening fence: the closing one must be the same run of backticks or tildes
  const prose = text.replace(/(^|\n)((`{3,}|~{3,})[^\n]*\n[\s\S]*?\n\3(?=\s|$))/g, (_whole, lead: string, block: string) => {
    code.push(block)
    return lead
  })
  return { prose, code: code.join("\n") }
}

const HEADING = /^\s{0,3}#{1,6} \S/m

function opensWithHeading(text: string) {
  return HEADING.test(text.trimStart())
}

/** How many of Markdown's marks stand in a text (a list is YAML's too, so one is not enough). */
function markdownMarks(text: string) {
  const marks = [
    HEADING,
    line("^\\s{0,3}[-*+] \\S"),
    line("^\\s{0,3}\\d+\\. \\S"),
    /\[[^\]\n]+\]\([^)\n]+\)/,
    line("^\\s{0,3}> ?\\S"),
    /\*\*[^*\n]+\*\*|__[^_\n]+__/,
    line("^\\s*\\|.*\\|\\s*$"),
    /!\[[^\]\n]*\]\([^)\n]+\)/,
    line("^(-{3,}|\\*{3,}) ?$"),
  ]
  return marks.filter((re) => re.test(text)).length
}

function byFingerprint(text: string): TextKind | null {
  // a word in a comment ("then", "done", "end") is not the language's
  const clean = text.replace(/\/\*[\s\S]*?\*\//g, "").replace(/^\s*(\/\/|#(?!!)).*$/gm, "")
  const ownMarks = new Map<TextKind, number>()
  let top: { kind: TextKind; score: number } | null = null
  let tied = false
  for (const f of FINGERPRINTS) {
    const own = f.strong.filter((re) => re.test(clean)).length
    const common = f.weak.filter((re) => re.test(clean)).length
    if (own === 0 && common < 3) continue
    ownMarks.set(f.kind, own)
    const score = own * STRONG + common
    if (!top || score > top.score) {
      top = { kind: f.kind, score }
      tied = false
    } else if (score === top.score) {
      tied = true
    }
  }
  if (!top || top.score < STRONG) return null
  // the wider language first, tie or not: every CSS mark is in SCSS too
  const wider = FINGERPRINTS.find((f) => f.kind.extension === HOLDS.get(top.kind.extension))?.kind
  if (wider && (ownMarks.get(wider) ?? 0) > 0) return wider
  return tied ? null : top.kind
}

/** A config file, a table or a log: known by their shape, once no language has claimed the text. */
function configOrTable(text: string): TextKind | null {
  const lines = text.split(/\r?\n/).filter((l) => l.trim() !== "" && !/^\s*[#;]/.test(l))
  if (lines.length < 2) return null

  const sections = lines.filter((l) => /^\s*\[{1,2}[\w."-]+\]{1,2}\s*$/.test(l)).length
  const assigns = lines.filter((l) => /^\s*[\w."-]+\s*=\s*\S/.test(l))
  if (sections >= 1 && assigns.length >= Math.max(2, lines.length / 2)) {
    const toml = assigns.some((l) => /=\s*["']/.test(l)) || /^\s*\[\[[\w."-]+\]\]\s*$/m.test(text) || /^\s*\[[\w-]+\.[\w."-]+\]\s*$/m.test(text)
    return toml ? { extension: "toml", name: "TOML" } : { extension: "ini", name: "INI" }
  }

  const keys = lines.filter((l) => /^ {0,4}[\w."-]+:(\s|$)/.test(l)).length
  const items = lines.filter((l) => /^\s*- (\S.*)?$/.test(l)).length
  if (keys >= Math.max(2, lines.length / 2) && items <= keys && !/[;{}]/.test(text)) {
    return { extension: "yaml", name: "YAML" }
  }

  if (sections === 0 && assigns.length >= lines.length * 0.7 && !/[;{}]/.test(text)) {
    const env = assigns.filter((l) => /^[A-Z][A-Z0-9_]+\s*=/.test(l)).length
    return env >= assigns.length * 0.8 ? { extension: "env", name: "an environment file" } : { extension: "properties", name: "a properties file" }
  }

  const commas = (s: string) => (s.match(/,/g) ?? []).length
  const first = commas(lines[0])
  if (first >= 2 && lines.slice(1, 6).every((l) => commas(l) === first)) return { extension: "csv", name: "a CSV table" }

  const stamped = lines.filter((l) => /^\[?\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}/.test(l) || /^\[?(INFO|WARN(ING)?|ERROR|DEBUG|FATAL|NOTICE)\]?:? /.test(l)).length
  if (stamped >= Math.max(2, lines.length * 0.8)) return { extension: "log", name: "a log" }
  return null
}

/** highlight.js over the first lines, counted only on a clear win over the runner-up. */
function byHighlight(text: string): TextKind | null {
  const candidates = FINGERPRINTS.map((f) => ({ kind: f.kind, id: HIGHLIGHT_ID[f.kind.extension] })).filter((c) => c.id && hljs.getLanguage(c.id))
  const result = hljs.highlightAuto(text, candidates.map((c) => c.id))
  if (!result.language) return null
  if (result.relevance < 8 || result.relevance < 2 * (result.secondBest?.relevance ?? 0)) return null
  return candidates.find((c) => c.id === result.language)?.kind ?? null
}
