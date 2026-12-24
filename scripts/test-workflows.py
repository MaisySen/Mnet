#!/usr/bin/env python3
"""Source-level invariants for the verification workflow itself.

Checks the hosted workflows, the local gate scripts and the documentation
index without running a workflow. It proves that the files say what the
workflow guide claims; it does not prove that a hosted run passed.
Standard library only. PyYAML is used solely to cross-check the small
parser below when it happens to be importable.
"""
import pathlib
import re
import shlex
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
WORKFLOWS = sorted((ROOT / ".github/workflows").glob("*.yml"))
# Shell entry points that decide pass or fail for a developer or for CI.
GATE_SCRIPTS = ["local-gates.sh", "fuzz-gates.sh", "check-secrets.sh", "verify.sh"]
# Every file whose `go test` selections must name tests that exist.
GO_TEST_SOURCES = WORKFLOWS + [
    ROOT / "scripts" / name
    for name in ["local-gates.sh", "fuzz-gates.sh", "session-validation.sh", "verify.sh"]
]
MAX_JOB_MINUTES = 60
# Every action is named by the commit it runs, with the release it came
# from as a trailing comment. A tag can be moved after review; a commit cannot.
PINNED_USE = re.compile(r"^\s*(?:-\s+)?uses:\s*(\S+)@([0-9a-f]{40})\s+#\s*v\d+\.\d+\.\d+\s*$")
# Workflows that only a maintainer can start, and may therefore read secrets.
SECRET_WORKFLOW_TRIGGERS = {"workflow_dispatch"}
FORBIDDEN_TRIGGERS = {"pull_request_target", "workflow_run", "issue_comment"}
READS_SECRET = re.compile(r"\$\{\{[^}]*\bsecrets\b")


class YamlError(ValueError):
    pass


def _strip_comment(text):
    quote = None
    for index, char in enumerate(text):
        if quote:
            if char == quote:
                quote = None
        elif char in "'\"":
            quote = char
        elif char == "#" and (index == 0 or text[index - 1] in " \t"):
            return text[:index].rstrip()
    return text.rstrip()


def _split_flow(text):
    items, depth, quote, start = [], 0, None, 0
    for index, char in enumerate(text):
        if quote:
            if char == quote:
                quote = None
        elif char in "'\"":
            quote = char
        elif char in "[{":
            depth += 1
        elif char in "]}":
            depth -= 1
        elif char == "," and depth == 0:
            items.append(text[start:index])
            start = index + 1
    tail = text[start:]
    if tail.strip():
        items.append(tail)
    return [item.strip() for item in items]


def _scalar(text):
    if text.startswith("[") and text.endswith("]"):
        return [_scalar(item) for item in _split_flow(text[1:-1])]
    if text.startswith("{") and text.endswith("}"):
        result = {}
        for item in _split_flow(text[1:-1]):
            key, _, value = item.partition(":")
            result[_scalar(key.strip())] = _scalar(value.strip())
        return result
    if len(text) >= 2 and text[0] == text[-1] == "'":
        return text[1:-1].replace("''", "'")
    if len(text) >= 2 and text[0] == text[-1] == '"':
        return text[1:-1].replace('\\"', '"').replace("\\\\", "\\")
    if re.fullmatch(r"-?\d+", text):
        return int(text)
    if text in ("true", "True"):
        return True
    if text in ("false", "False"):
        return False
    if text in ("null", "~", ""):
        return None
    return text


_KEY = re.compile(r"""^([A-Za-z0-9_.-]+|'[^']*'|"[^"]*"):(?:[ \t]+(.*))?$""")


class _Parser:
    """The YAML subset the workflows use: block maps and lists, flow
    lists, literal and folded scalars, quoted and plain scalars."""

    def __init__(self, text):
        if re.search(r"(?m)^ *\t", text):
            raise YamlError("tab indentation")
        self.lines = text.split("\n")
        self.index = 0

    def _peek(self):
        while self.index < len(self.lines):
            line = self.lines[self.index]
            stripped = line.strip()
            if not stripped or stripped.startswith("#"):
                self.index += 1
                continue
            return len(line) - len(line.lstrip(" ")), stripped
        return None

    @staticmethod
    def _is_item(content):
        return content == "-" or content.startswith("- ")

    def parse(self):
        token = self._peek()
        if token is None:
            return None
        value = self._block(token[0])
        if self._peek() is not None:
            raise YamlError("unparsed content at line %d" % (self.index + 1))
        return value

    def _block(self, indent):
        token = self._peek()
        if token is None or token[0] < indent:
            return None
        if self._is_item(token[1]):
            return self._sequence(token[0])
        return self._mapping(token[0])

    def _mapping(self, indent):
        result = {}
        while True:
            token = self._peek()
            if token is None or token[0] < indent or self._is_item(token[1]):
                break
            if token[0] > indent:
                raise YamlError("unexpected indentation at line %d" % (self.index + 1))
            match = _KEY.match(token[1])
            if not match:
                raise YamlError("expected a key at line %d" % (self.index + 1))
            key = _scalar(match.group(1))
            if key in result:
                raise YamlError("duplicate key %r at line %d" % (key, self.index + 1))
            self.index += 1
            result[key] = self._value(match.group(2) or "", indent)
        return result

    def _value(self, rest, indent):
        if re.fullmatch(r"[|>][+-]?(?:[ \t]+#.*)?", rest):
            return self._block_scalar(rest[0], rest[1:2], indent)
        rest = _strip_comment(rest)
        if rest:
            return _scalar(rest)
        token = self._peek()
        if token and token[0] > indent:
            return self._block(token[0])
        if token and token[0] == indent and self._is_item(token[1]):
            return self._sequence(indent)
        return None

    def _block_scalar(self, style, chomp, indent):
        collected = []
        while self.index < len(self.lines):
            line = self.lines[self.index]
            if line.strip() and len(line) - len(line.lstrip(" ")) <= indent:
                break
            collected.append(line)
            self.index += 1
        while collected and not collected[-1].strip():
            collected.pop()
        if not collected:
            return ""
        width = min(len(line) - len(line.lstrip(" ")) for line in collected if line.strip())
        body = [line[width:] if line.strip() else "" for line in collected]
        if style == "|":
            text = "\n".join(body)
        else:
            text = re.sub(r"(?<!\n)\n(?!\n)", " ", "\n".join(body))
        return text if chomp == "-" else text + "\n"

    def _sequence(self, indent):
        result = []
        while True:
            token = self._peek()
            if token is None or token[0] != indent or not self._is_item(token[1]):
                break
            content = token[1][1:].lstrip()
            if not content:
                self.index += 1
                result.append(self._block(indent + 1))
            elif _KEY.match(content) and content[0] not in "'\"[{":
                inner = indent + len(token[1]) - len(content)
                self.lines[self.index] = " " * inner + content
                result.append(self._mapping(inner))
            else:
                self.index += 1
                result.append(_scalar(_strip_comment(content)))
        return result


def parse_yaml(text):
    return _Parser(text).parse()


def load_workflow(path):
    data = parse_yaml(path.read_text())
    if not isinstance(data, dict) or not isinstance(data.get("jobs"), dict):
        raise YamlError("%s has no jobs" % path.name)
    return data


def triggers(workflow):
    on = workflow.get("on")
    if isinstance(on, str):
        return {on}
    if isinstance(on, list):
        return set(on)
    return set(on or {})


def steps(workflow):
    """Yield (job name, job, step) for every step of every job."""
    for name, job in workflow["jobs"].items():
        for step in job.get("steps") or []:
            yield name, job, step


def _shell(workflow, job, step):
    for scope in (step, (job.get("defaults") or {}).get("run") or {},
                  (workflow.get("defaults") or {}).get("run") or {}):
        if scope.get("shell"):
            return scope["shell"]
    return None


def matrix_cells(job):
    """The values of `matrix` in each job that a matrix makes."""
    matrix = dict((job.get("strategy") or {}).get("matrix") or {})
    include = matrix.pop("include", None)
    if "exclude" in matrix or include is not None and matrix:
        raise ValueError("a matrix is either lists or an include list here")
    if include is not None:
        return [dict(cell) for cell in include]
    cells = [{}]
    for key, values in matrix.items():
        cells = [{**cell, key: value} for cell in cells for value in (values if isinstance(values, list) else [values])]
    return cells


_CONDITION_TOKEN = re.compile(r"\s*(==|!=|&&|\|\||[!()]|'(?:[^']|'')*'|[A-Za-z_][\w.-]*)")


def condition_holds(condition, values):
    """Evaluate a step's `if:` with values, a map of context names.

    Handles the part of GitHub's expressions that the workflows use: names,
    quoted strings, ==, !=, !, &&, ||, brackets and the status functions, for
    a job in which nothing failed. Anything else is a ValueError, never a guess.
    """
    text = str(condition).strip()
    if text.startswith("${{") and text.endswith("}}"):
        text = text[3:-2].strip()
    tokens, position = [], 0
    while position < len(text):
        match = _CONDITION_TOKEN.match(text, position)
        if not match:
            raise ValueError("cannot read %r in %r" % (text[position:], condition))
        tokens.append(match.group(1))
        position = match.end()

    def take(*expected):
        if tokens and tokens[0] in expected:
            return tokens.pop(0)
        return None

    def either():
        value = both()
        while take("||"):
            other = both()
            value = value or other
        return value

    def both():
        value = compared()
        while take("&&"):
            other = compared()
            value = value and other
        return value

    def compared():
        value = single()
        operator = take("==", "!=")
        if operator is None:
            return value
        other = single()
        # Strings compare without regard to case, and a missing value equals none.
        same = [side.lower() if isinstance(side, str) else side for side in (value, other)]
        return (same[0] == same[1]) == (operator == "==")

    def single():
        if take("!"):
            return not single()
        if take("("):
            value = either()
            if not take(")"):
                raise ValueError("unbalanced brackets in %r" % condition)
            return value
        if not tokens or not re.match(r"['A-Za-z_]", tokens[0]):
            raise ValueError("cannot read %r" % condition)
        token = tokens.pop(0)
        if token.startswith("'"):
            return token[1:-1].replace("''", "'")
        if take("("):
            if token not in STATUS_FUNCTIONS or not take(")"):
                raise ValueError("unknown function %s in %r" % (token, condition))
            return STATUS_FUNCTIONS[token]
        if token not in values and not token.startswith("matrix."):
            raise ValueError("unknown name %s in %r" % (token, condition))
        return values.get(token)

    result = either()
    if tokens:
        raise ValueError("cannot read %r" % condition)
    return bool(result)


STATUS_FUNCTIONS = {"always": True, "success": True, "failure": False, "cancelled": False}


def runner_os(label):
    for prefix, system in (("windows", "Windows"), ("macos", "macOS"), ("ubuntu", "Linux")):
        if label.startswith(prefix):
            return system
    raise ValueError("unknown runner %r" % label)


def step_label(step):
    return step.get("name") or step.get("uses") or step.get("run")


def steps_that_run(job, cell):
    """The steps of a matrix job that run in one cell when nothing fails."""
    values = {"runner.os": runner_os(cell["os"])}
    values.update(("matrix." + key, value) for key, value in cell.items())
    chosen = []
    for step in job["steps"]:
        runs = condition_holds(step.get("if", "always()"), values)
        if "id" in step:
            values["steps.%s.outcome" % step["id"]] = "success" if runs else "skipped"
        if runs:
            chosen.append(step)
    return chosen


# Every job of a matrix needs these for itself.
SETUP_ACTIONS = ("actions/checkout", "actions/setup-go")
# The steps of native-platform that no Mac runs. A step that is not named here
# has to run on one macOS half, so a slip in a condition cannot drop it.
WINDOWS_ONLY_STEPS = {
    "ffmpeg for the real Windows desktop checks",
    "real Windows desktop of this runner (consent box, capture, video, input)",
    "programs and Wintun for the whole Windows host",
    "whole session host of this Windows runner, viewed over Mnet",
    "remove what the whole Windows host left, also after a failure",
    "retain pictures of the runner's own desktop",
    "native Windows SCM lifecycle (offline fixture, no Wintun)",
}


def misplaced_steps(job):
    """What is wrong with where the steps of native-platform run."""
    cells = matrix_cells(job)
    windows = [cell for cell in cells if runner_os(cell["os"]) == "Windows"]
    macs = [cell for cell in cells if runner_os(cell["os"]) == "macOS"]
    if len(windows) != 1 or len(macs) != 2 or len(cells) != 3:
        return ["want one Windows job and two macOS halves, not %s" % cells]
    on_windows = steps_that_run(job, windows[0])
    halves = [steps_that_run(job, cell) for cell in macs]
    problems = []
    for step in job["steps"]:
        label = step_label(step)
        setup = str(step.get("uses", "")).split("@")[0] in SETUP_ACTIONS
        want = 2 if setup else 0 if label in WINDOWS_ONLY_STEPS else 1
        count = sum(any(step is ran for ran in half) for half in halves)
        if count != want:
            problems.append("runs on %d macOS halves, not %d: %s" % (count, want, label))
        if (setup or label in WINDOWS_ONLY_STEPS) and not any(step is ran for ran in on_windows):
            problems.append("does not run on Windows: " + label)
    for half in halves:
        # A file that one step leaves for another has to come from the same half.
        made = set()
        for step in half:
            script = str(step.get("run", ""))
            made.update(re.findall(r'-o "\$RUNNER_TEMP/([\w.-]+)"', script))
            for name in re.findall(r'\$RUNNER_TEMP/([\w.-]+)', script):
                if name not in made:
                    problems.append("%s is not made in the same macOS half: %s" % (name, step_label(step)))
    return problems


POWERSHELL_STATUS_CHECK = re.compile(r"\$LASTEXITCODE\s+-ne\s+0.*\bexit\b")


def may_run_powershell(workflow, job, step):
    """True when a step can run under PowerShell, the Windows default."""
    shell = _shell(workflow, job, step)
    if shell in ("pwsh", "powershell"):
        return True
    if shell is not None:
        return False
    runs_on = str(job.get("runs-on", ""))
    targets = [runs_on]
    if "matrix." in runs_on:
        targets = [str(value) for cell in matrix_cells(job) for value in cell.values()]
    if not any("windows" in target.lower() for target in targets):
        return False
    return re.search(r"runner\.os\s*==\s*'(?:macOS|Linux)'", str(step.get("if", ""))) is None


def unchecked_powershell_commands(script):
    """Commands whose failure PowerShell would not turn into a failed step.

    PowerShell keeps running after a native command exits non-zero, and the
    step reports only the last command's status. Every earlier command
    needs an explicit $LASTEXITCODE check on the next line.
    """
    commands = [line.strip() for line in logical_lines(script)
                if line.strip() and not line.strip().startswith("#")]
    unchecked = []
    for index, command in enumerate(commands[:-1]):
        if POWERSHELL_STATUS_CHECK.search(command) or POWERSHELL_STATUS_CHECK.search(commands[index + 1]):
            continue
        unchecked.append(command)
    return unchecked


def unquoted(text):
    """Shell text with quoted strings and comments blanked out."""
    text = re.sub(r"'[^']*'", "''", text)
    text = re.sub(r'"(?:\\.|[^"\\])*"', '""', text)
    return re.sub(r"(?m)(?:^|\s)#.*$", "", text)


def has_pipeline(script):
    return re.search(r"(?<!\|)\|(?!\|)", unquoted(script)) is not None


def swallows_failure(script):
    bare = unquoted(script)
    return [pattern for pattern in (r"\|\|\s*true\b", r"\|\|\s*:(?:\s|;|$)", r"\bset\s+\+e\b")
            if re.search(pattern, bare)]


def logical_lines(text):
    """Shell lines with backslash continuations joined."""
    joined, pending = [], ""
    for line in text.split("\n"):
        if line.rstrip().endswith("\\"):
            pending += line.rstrip()[:-1] + " "
            continue
        joined.append(pending + line)
        pending = ""
    if pending:
        joined.append(pending)
    return joined


def go_test_commands(text):
    """Yield (line, packages, run pattern, fuzz pattern, flags) per `go test`."""
    for line in logical_lines(text):
        if not re.search(r"\bgo\s+test\b", unquoted(line)):
            continue
        try:
            tokens = shlex.split(line, comments=True)
        except ValueError:
            yield line, None, None, None, []
            continue
        for index in range(len(tokens) - 1):
            if tokens[index] != "go" or tokens[index + 1] != "test":
                continue
            arguments, options, packages, flags = tokens[index + 2:], {}, [], []
            position = 0
            while position < len(arguments):
                argument = arguments[position]
                if argument in ("&&", "||", ";", "|"):
                    break
                name, has_value, value = argument.partition("=")
                if name in ("-run", "-fuzz", "-list"):
                    if not has_value:
                        position += 1
                        value = arguments[position] if position < len(arguments) else ""
                    options[name] = value
                elif argument.startswith("./"):
                    packages.append(argument)
                elif argument.startswith("-"):
                    flags.append(argument)
                position += 1
            if "-c" in flags or "-list" in options:
                continue  # builds or lists a test binary; selects nothing to run
            yield line, packages, options.get("-run"), options.get("-fuzz"), flags


_TEST_FUNC = re.compile(r"(?m)^func ((?:Test|Fuzz|Example)\w*)\(")


def test_functions(package):
    directory = ROOT / package
    names = set()
    for source in directory.glob("*_test.go"):
        names.update(_TEST_FUNC.findall(source.read_text()))
    return names


def unmatched_selections(text):
    """Problems with the `go test` selections in one file's text."""
    problems = []
    for line, packages, run, fuzz, flags in go_test_commands(text):
        where = line.strip()
        if packages is None:
            problems.append("cannot parse: " + where)
            continue
        if any(re.fullmatch(r"-count=0+", flag) for flag in flags):
            problems.append("-count=0 runs nothing: " + where)
        if not packages:
            problems.append("no package: " + where)
            continue
        recursive = [package for package in packages if package.endswith("...")]
        if recursive and (run or fuzz):
            problems.append("a -run or -fuzz selection needs explicit packages: " + where)
            continue
        if recursive:
            continue
        for package in packages:
            names = test_functions(package)
            if not names:
                problems.append("%s has no tests: %s" % (package, where))
                continue
            if fuzz is not None:
                hits = [name for name in names if name.startswith("Fuzz") and re.search(fuzz, name)]
                if len(hits) != 1:
                    problems.append("-fuzz %r matches %d targets in %s" % (fuzz, len(hits), package))
                if run != "^$":
                    problems.append("fuzzing must not also select tests: " + where)
                continue
            if run is None:
                continue
            for alternative in run.split("|"):
                first = alternative.split("/")[0]
                if not any(re.search(first, name) for name in names):
                    problems.append("-run alternative %r matches no test in %s" % (alternative, package))
    return problems


_REPO_FILE = re.compile(r"(?<![\w.-])((?:scripts|prototype|android|ios|ios-tests|docs)/[\w./-]*\.[A-Za-z0-9]+)(?![\w*/-])")


def repo_files(text):
    """Repository file paths (with an extension) that a text names."""
    return set(_REPO_FILE.findall(text))


def _mentions(text, path):
    """True when text names a repository file by path or sibling name."""
    relative = path.relative_to(ROOT).as_posix()
    if re.search(r"(?<![\w.-])" + re.escape(relative) + r"(?![\w-])", text):
        return True
    if path.parent == ROOT / "scripts":
        return re.search(r"(?<![\w.-])" + re.escape(path.name) + r"(?![\w-])", text) is not None
    return False


def _mentions_directory(text, directory):
    relative = directory.relative_to(ROOT).as_posix()
    # The directory itself, `dir/.` or a `dir/*Suffix.ext` glob; not a longer path.
    return re.search(r"(?<![\w.-])" + re.escape(relative) + r"(?:/\.|/\*\w*\.\w+)?(?![\w/.*-])", text) is not None


def reachable_text(entry_texts):
    """Entry text plus the text of every script it names, transitively."""
    scripts = [path for path in sorted((ROOT / "scripts").iterdir()) if path.is_file()]
    scripts += [ROOT / "android/build.sh", ROOT / "android/build-aab.sh", ROOT / "ios/build-go.sh"]
    reached, texts = set(), list(entry_texts)
    changed = True
    while changed:
        changed = False
        combined = "\n".join(texts)
        for script in scripts:
            if script not in reached and script.suffix in (".sh", ".py", ".mjs", ".ps1") and _mentions(combined, script):
                reached.add(script)
                texts.append(script.read_text(errors="replace"))
                changed = True
    return "\n".join(texts), reached


def run_text(workflow):
    return "\n".join(step["run"] for _, _, step in steps(workflow) if isinstance(step.get("run"), str))


def self_tests():
    scripts = ROOT / "scripts"
    found = sorted(scripts.glob("test-*.py")) + sorted(scripts.glob("test-*.sh"))
    found += sorted(scripts.glob("*.test.mjs")) + sorted((ROOT / "prototype").glob("*.test.mjs"))
    return found


def platform_tests():
    found = []
    for pattern in ("android/**/*Test.java", "ios-tests/*Test.swift"):
        found += sorted(ROOT.glob(pattern))
    return found


def local_gate_commands():
    """The command of every `run NAME command...` line in local-gates.sh."""
    commands = []
    for line in (ROOT / "scripts/local-gates.sh").read_text().split("\n"):
        match = re.match(r"run\s+(\S+)\s+(.*)$", line)
        if match:
            commands.append((match.group(1), match.group(2)))
    return commands


def normalize_command(command):
    command = re.sub(r"\$\{\w+:-([^}]*)\}", r"\1", command)
    command = re.sub(r"^env\s+", "", command.strip())
    return " ".join(command.replace("'", "").replace('"', "").split())


def markdown_links(text):
    return re.findall(r"\[[^\]]*\]\(([^)\s]+)\)", text)


class ParserTests(unittest.TestCase):
    SAMPLE = (
        "name: sample # trailing\n"
        "on:\n"
        "  push:\n"
        "    branches: [main, 'release/1']\n"
        "  workflow_dispatch:\n"
        "permissions:\n"
        "  contents: read\n"
        "jobs:\n"
        "  one:\n"
        "    timeout-minutes: 12\n"
        "    steps:\n"
        "      - uses: actions/checkout@v4\n"
        "      - name: two lines\n"
        "        if: always() && runner.os == 'macOS'\n"
        "        run: |\n"
        "          echo a | grep a\n"
        "\n"
        "          echo '# not a comment'\n"
        "        env:\n"
        "          KEY: ${{ runner.temp }}/x\n"
        "      - run: echo done\n"
    )

    def test_subset(self):
        data = parse_yaml(self.SAMPLE)
        self.assertEqual(data["name"], "sample")
        self.assertEqual(data["on"]["push"]["branches"], ["main", "release/1"])
        self.assertIsNone(data["on"]["workflow_dispatch"])
        job = data["jobs"]["one"]
        self.assertEqual(job["timeout-minutes"], 12)
        self.assertEqual(job["steps"][0], {"uses": "actions/checkout@v4"})
        self.assertEqual(job["steps"][1]["run"], "echo a | grep a\n\necho '# not a comment'\n")
        self.assertEqual(job["steps"][1]["env"]["KEY"], "${{ runner.temp }}/x")
        self.assertEqual(job["steps"][2], {"run": "echo done"})

    def test_rejects_what_it_cannot_read(self):
        for text in ("a: 1\n   b: 2\n", "a: 1\na: 2\n", "a:\n\t- b\n", "just text\n"):
            with self.subTest(text=text):
                with self.assertRaises(YamlError):
                    parse_yaml(text)

    def test_matches_pyyaml_when_importable(self):
        try:
            import yaml
        except ImportError:
            self.skipTest("PyYAML is not importable; the subset parser stands alone")
        for path in WORKFLOWS:
            with self.subTest(workflow=path.name):
                expected = yaml.safe_load(path.read_text())
                expected["on"] = expected.pop(True)  # YAML 1.1 reads the key `on` as a boolean
                self.assertEqual(parse_yaml(path.read_text()), expected)


class ShellTextTests(unittest.TestCase):
    def test_pipeline_detection(self):
        self.assertTrue(has_pipeline("emulator -list-avds | grep -Fx name"))
        self.assertFalse(has_pipeline("go test -run 'TestA|TestB' ./x || exit 1"))
        self.assertFalse(has_pipeline("echo ok # a | b"))

    def test_swallowed_failure_detection(self):
        self.assertTrue(swallows_failure("go test ./... || true"))
        self.assertTrue(swallows_failure("make check || :"))
        self.assertTrue(swallows_failure("set +e\ngo vet ./..."))
        self.assertFalse(swallows_failure("echo 'x || true'\nfoo || exit 1"))

    def test_go_test_selection_is_checked(self):
        good = "MNET_MESH_STRESS=1 go test -race -count=1 ./cmd/mnetd -run '^TestMeshFileStress$'"
        self.assertEqual(unmatched_selections(good), [])
        self.assertEqual(unmatched_selections("go test -c -o out ./cmd/mnetd"), [])
        for bad in (
            "go test ./cmd/mnetd -run '^TestNoSuchMnetTest$'",
            "go test ./cmd/mnetd -run 'TestMeshFileStress|TestNoSuchMnetTest'",
            "go test -run=^TestNoSuchMnetTest$ ./cmd/mnetd",
            "go test -count=3 ./... -run TestMeshFileStress",
            "go test -count=0 ./cmd/mnetd",
            "go test ./internal/version",
            "go test -run '^$' -fuzz '^FuzzNoSuchTarget$' ./internal/stun",
            "go test -run '^$' -fuzz 'Fuzz' ./internal/session ./internal/stun -fuzztime=1x",
            "go test -fuzz '^FuzzParseResponse$' ./internal/stun",
            "go test ./cmd/mnetd -run 'unterminated",
        ):
            with self.subTest(command=bad):
                self.assertTrue(unmatched_selections(bad))

    def test_powershell_status_checks(self):
        self.assertEqual(unchecked_powershell_commands("go test ./a"), [])
        self.assertEqual(unchecked_powershell_commands(
            "go build ./a\nif ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\n./run.ps1"), [])
        self.assertEqual(unchecked_powershell_commands("go test ./a\ngo test ./b"), ["go test ./a"])
        windows = {"runs-on": "${{ matrix.os }}", "strategy": {"matrix": {"os": ["windows-latest", "macos-latest"]}}}
        self.assertTrue(may_run_powershell({}, windows, {"run": "x"}))
        self.assertFalse(may_run_powershell({}, windows, {"run": "x", "if": "runner.os == 'macOS'"}))
        self.assertFalse(may_run_powershell({}, windows, {"run": "x", "shell": "bash"}))
        listed = {"runs-on": "${{ matrix.os }}", "strategy": {"matrix": {"include": [{"os": "windows-latest"}, {"os": "macos-latest", "part": "a"}]}}}
        self.assertTrue(may_run_powershell({}, listed, {"run": "x"}))
        self.assertFalse(may_run_powershell({}, {"runs-on": "ubuntu-latest"}, {"run": "x"}))
        self.assertTrue(may_run_powershell({}, {"runs-on": "ubuntu-latest"}, {"run": "x", "shell": "pwsh"}))

    def test_conditions(self):
        mac = {"runner.os": "macOS", "matrix.part": "one", "steps.files.outcome": "skipped"}
        for condition, want in (
            ("runner.os == 'macOS'", True),
            ("runner.os == 'macos' && matrix.part == 'two'", False),
            ("runner.os == 'Windows' || matrix.part == 'one'", True),
            ("matrix.part != 'one'", False),
            ("matrix.other == 'one'", False),
            ("${{ !cancelled() && (runner.os == 'Windows' || matrix.part == 'one') }}", True),
            ("${{ !cancelled() && steps.files.outcome == 'success' }}", False),
            ("always() && runner.os == 'Windows'", False),
            ("runner.os == 'Windows' && matrix.part == 'two' || always()", True),
        ):
            with self.subTest(condition=condition):
                self.assertEqual(condition_holds(condition, mac), want)
        for condition in ("runner.arch == 'X64'", "contains(matrix.part, 'o')", "matrix.part == 1", "(always()", "always() always()", ""):
            with self.subTest(condition=condition):
                with self.assertRaises(ValueError):
                    condition_holds(condition, mac)

    def test_matrix_cells(self):
        def cells(matrix):
            return matrix_cells({"strategy": {"matrix": matrix}})
        self.assertEqual(matrix_cells({}), [{}])
        self.assertEqual(cells({"api": [34, 36]}), [{"api": 34}, {"api": 36}])
        self.assertEqual(len(cells({"api": [34, 36], "abi": ["x86", "arm"]})), 4)
        self.assertEqual(cells({"include": [{"os": "a"}, {"os": "b", "part": "c"}]}), [{"os": "a"}, {"os": "b", "part": "c"}])
        with self.assertRaises(ValueError):
            cells({"api": [34], "include": [{"api": 36}]})

    def test_command_normalization(self):
        self.assertEqual(
            normalize_command('env A=1 go test -count="${TEST_COUNT:-1}" -run ^TestX$'),
            normalize_command("A=1 go test -count=1 -run '^TestX$'"))


class WorkflowTests(unittest.TestCase):
    maxDiff = None

    @classmethod
    def setUpClass(cls):
        cls.workflows = {path.name: load_workflow(path) for path in WORKFLOWS}

    def check_each(self, check):
        for name, workflow in self.workflows.items():
            with self.subTest(workflow=name):
                check(name, workflow)

    def test_expected_workflows_exist(self):
        self.assertIn("ci.yml", self.workflows)
        self.assertGreaterEqual(len(self.workflows), 6)

    def test_token_is_read_only(self):
        def check(name, workflow):
            self.assertEqual(workflow.get("permissions"), {"contents": "read"},
                             "top-level permissions must be exactly contents: read")
            for job_name, job in workflow["jobs"].items():
                self.assertIn(job.get("permissions", {"contents": "read"}), ({}, {"contents": "read"}), job_name)
        self.check_each(check)

    def test_triggers_cannot_hand_secrets_to_untrusted_code(self):
        def check(name, workflow):
            used = triggers(workflow)
            self.assertTrue(used, "no trigger")
            self.assertFalse(used & FORBIDDEN_TRIGGERS)
            if READS_SECRET.search((ROOT / ".github/workflows" / name).read_text()):
                self.assertLessEqual(used, SECRET_WORKFLOW_TRIGGERS,
                                     "a workflow that reads secrets may only be started by hand")
        self.check_each(check)

    def test_every_job_is_bounded(self):
        def check(name, workflow):
            for job_name, job in workflow["jobs"].items():
                minutes = job.get("timeout-minutes")
                self.assertIsInstance(minutes, int, "%s needs timeout-minutes" % job_name)
                self.assertTrue(0 < minutes <= MAX_JOB_MINUTES, job_name)
        self.check_each(check)

    def test_runs_are_serialized_or_superseded(self):
        def check(name, workflow):
            concurrency = workflow.get("concurrency")
            self.assertIsInstance(concurrency, dict, "top-level concurrency is required")
            self.assertTrue(concurrency.get("group"))
            self.assertIn("cancel-in-progress", concurrency)
        self.check_each(check)

    def test_matrices_stay_small(self):
        def check(name, workflow):
            for job_name, job in workflow["jobs"].items():
                size = len(matrix_cells(job))
                most = 3 if job_name == "native-platform" else 2  # Windows and two macOS halves
                self.assertLessEqual(size, most, "%s matrix has %d cells" % (job_name, size))
        self.check_each(check)

    def test_actions_are_pinned_to_commits(self):
        for path in WORKFLOWS:
            for number, line in enumerate(path.read_text().splitlines(), 1):
                if not re.match(r"^\s*(?:-\s+)?uses:", line):
                    continue
                self.assertRegex(line, PINNED_USE,
                                 "%s:%d must name a full commit and its release, "
                                 "as in `uses: owner/action@<40 hex> # v1.2.3`" % (path.name, number))

    def test_toolchain_versions_are_not_floating(self):
        def check(name, workflow):
            for job_name, _, step in steps(workflow):
                if str(step.get("uses", "")).startswith("actions/setup-go@"):
                    self.assertEqual(step.get("with"), {"go-version-file": "go.mod"}, job_name)
            floating = re.findall(r"\S+@latest\b", run_text(workflow))
            self.assertEqual(floating, [], "installs must name a version")
        self.check_each(check)

    def test_no_step_hides_a_failure(self):
        def check(name, workflow):
            for job_name, job in workflow["jobs"].items():
                self.assertNotIn("continue-on-error", job, job_name)
            for job_name, job, step in steps(workflow):
                label = "%s: %s" % (job_name, step.get("name") or step.get("uses") or step.get("run"))
                self.assertNotIn("continue-on-error", step, label)
                script = step.get("run")
                if not isinstance(script, str):
                    continue
                self.assertEqual(swallows_failure(script), [], label)
                if has_pipeline(script):
                    self.assertEqual(_shell(workflow, job, step), "bash",
                                     label + ": a pipeline needs `shell: bash` so pipefail is on")
        self.check_each(check)

    def test_powershell_steps_cannot_hide_an_earlier_failure(self):
        def check(name, workflow):
            for job_name, job, step in steps(workflow):
                script = step.get("run")
                if isinstance(script, str) and may_run_powershell(workflow, job, step):
                    self.assertEqual(unchecked_powershell_commands(script), [],
                                     "%s: %s: on Windows only the last command decides this step"
                                     % (job_name, step.get("name")))
        self.check_each(check)

    def test_untrusted_values_do_not_reach_shell_text(self):
        def check(name, workflow):
            for job_name, _, step in steps(workflow):
                script = step.get("run")
                if not isinstance(script, str):
                    continue
                for expression in re.findall(r"\$\{\{(.*?)\}\}", script):
                    context = expression.strip().split(".")[0]
                    self.assertIn(context, ("matrix", "runner"),
                                  "%s: pass ${{%s}} through env, not into the script" % (job_name, expression))
        self.check_each(check)

    def test_referenced_repository_files_exist(self):
        def check(name, workflow):
            missing = [path for path in sorted(repo_files(run_text(workflow))) if not (ROOT / path).exists()]
            self.assertEqual(missing, [], "%s names files that do not exist" % name)
        self.check_each(check)

    def test_go_test_selections_match_existing_tests(self):
        for source in GO_TEST_SOURCES:
            with self.subTest(source=source.name):
                self.assertTrue(source.exists(), "%s is missing" % source.name)
                if source.suffix == ".yml":
                    text = run_text(load_workflow(source))
                else:
                    text = source.read_text()
                self.assertEqual(unmatched_selections(text), [])

    def test_ci_runs_every_self_test(self):
        text, _ = reachable_text([run_text(self.workflows["ci.yml"])])
        found = self_tests()
        self.assertGreaterEqual(len(found), 25)
        missing = [path.relative_to(ROOT).as_posix() for path in found if not _mentions(text, path)]
        self.assertEqual(missing, [], "self-tests that ci.yml never runs")

    def test_invite_rules_run_on_every_desktop_system(self):
        # The same link must be read the same way on every system that can
        # run `mnet up LINK`; the Linux job covers it through ./...
        job = self.workflows["ci.yml"]["jobs"]["native-platform"]
        systems = [runner_os(cell["os"]) for cell in matrix_cells(job) for step in steps_that_run(job, cell)
                   if re.search(r"go test [^\n]*\./internal/invite\b", str(step.get("run", "")))]
        self.assertEqual(sorted(systems), ["Windows", "macOS"])

    def test_every_macos_step_runs_in_exactly_one_half(self):
        job = self.workflows["ci.yml"]["jobs"]["native-platform"]
        self.assertEqual(misplaced_steps(job), [])
        # What the check has to find, tried on copies of the job.
        def broken(name, condition):
            changed = [{**step, "if": condition} if str(step_label(step)).startswith(name) else step for step in job["steps"]]
            self.assertNotEqual(changed, job["steps"], name)
            return "\n".join(misplaced_steps({**job, "steps": changed}))
        self.assertIn("runs on 2 macOS halves, not 1: native build", broken("native build", "always()"))
        self.assertIn("runs on 0 macOS halves, not 1: native invite", broken("native invite", "runner.os == 'Windows' || matrix.part == 'package'"))
        self.assertIn("runs on 0 macOS halves, not 1: native macOS actual launchd", broken("native macOS actual launchd", "runner.os == 'Windows'"))
        self.assertIn("runs on 1 macOS halves, not 2: actions/checkout", broken("actions/checkout", "matrix.part == 'system'"))
        self.assertIn("does not run on Windows: native Windows SCM", broken("native Windows SCM", "runner.os == 'Linux'"))
        self.assertIn("mnetd-plist is not made in the same macOS half", broken("native macOS actual launchd", "matrix.part == 'packages'"))

    def test_some_workflow_runs_every_platform_test(self):
        text, _ = reachable_text([run_text(workflow) for workflow in self.workflows.values()])
        found = platform_tests()
        self.assertGreaterEqual(len(found), 24)
        missing = []
        for path in found:
            parents = [parent for parent in path.parents
                       if ROOT in parent.parents and len(parent.relative_to(ROOT).parts) >= 2]
            if not (_mentions(text, path) or any(_mentions_directory(text, parent) for parent in parents)):
                missing.append(path.relative_to(ROOT).as_posix())
        self.assertEqual(missing, [], "platform tests that no workflow compiles or runs")
        ci = run_text(self.workflows["ci.yml"])
        self.assertRegex(ci, r"(?m)test-android-framework\.sh$")
        self.assertRegex(ci, r"(?m)test-android-framework\.sh vpn$")


class GateScriptTests(unittest.TestCase):
    def test_gate_scripts_fail_closed(self):
        for name in GATE_SCRIPTS:
            with self.subTest(script=name):
                path = ROOT / "scripts" / name
                self.assertTrue(path.exists(), "%s is missing" % name)
                text = path.read_text()
                self.assertTrue(text.startswith("#!/bin/sh\n"))
                self.assertRegex(text, r"(?m)^set -eu$")
                self.assertEqual(swallows_failure(text), [])

    def test_ci_runs_every_local_gate(self):
        ci = normalize_command(run_text(load_workflow(ROOT / ".github/workflows/ci.yml")))
        commands = local_gate_commands()
        self.assertGreaterEqual(len(commands), 12)
        missing = [name for name, command in commands if normalize_command(command) not in ci]
        self.assertEqual(missing, [], "local gates that ci.yml does not run with the same command")

    def test_local_gate_and_ci_run_this_check(self):
        ci = run_text(load_workflow(ROOT / ".github/workflows/ci.yml"))
        local = (ROOT / "scripts/local-gates.sh").read_text()
        self.assertTrue("python3 scripts/test-workflows.py" in ci, "ci.yml does not run this check")
        self.assertTrue("python3 scripts/test-workflows.py" in local, "local-gates.sh does not run this check")


class DocsIndexTests(unittest.TestCase):
    def test_index_links_resolve(self):
        docs = ROOT / "docs"
        broken = []
        for link in markdown_links((docs / "README.md").read_text()):
            if re.match(r"[a-z]+:", link) or link.startswith("#"):
                continue
            if not (docs / link.split("#")[0]).resolve().exists():
                broken.append(link)
        self.assertEqual(broken, [])

    def test_workflow_guide_is_indexed_and_names_real_files(self):
        docs = ROOT / "docs"
        guide = docs / "workflow.md"
        self.assertTrue(guide.exists(), "docs/workflow.md is missing")
        self.assertIn("(workflow.md)", (docs / "README.md").read_text())
        text = guide.read_text()
        optional = {"scripts/samsung-device-acceptance.sh"}  # written separately; verify.sh checks for it at run time
        # Named because a step installs it: made by android/build.sh and ignored by git.
        built = {"android/out/mnet.apk"}
        ignored = (ROOT / ".gitignore").read_text()
        self.assertIn("/android/out/", ignored)
        self.assertIn("OUT=$ROOT/android/out", (ROOT / "android/build.sh").read_text())
        for path in sorted(repo_files(text) - optional - built):
            self.assertTrue((ROOT / path).exists(), "workflow guide names missing %s" % path)
        for entry in ("scripts/verify.sh", "scripts/local-gates.sh", "scripts/test-workflows.py", "scripts/release-build.sh"):
            self.assertIn(entry, text)


if __name__ == "__main__":
    unittest.main()
