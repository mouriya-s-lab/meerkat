
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Change {
    Same,
    Added,
    Removed,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct DiffLine<'a> {
    pub change: Change,
    pub old: Option<usize>,
    pub new: Option<usize>,
    pub text: &'a str,
}

pub fn diff<'a>(old: &'a str, new: &'a str) -> Vec<DiffLine<'a>> {
    diff_bounded(old, new, MAX_EDITS)
}

const MAX_EDITS: usize = 2000;

pub fn diff_bounded<'a>(old: &'a str, new: &'a str, max_edits: usize) -> Vec<DiffLine<'a>> {
    let a: Vec<&str> = old.lines().collect();
    let b: Vec<&str> = new.lines().collect();
    let prefix = a.iter().zip(&b).take_while(|(x, y)| x == y).count();
    let suffix = a[prefix..]
        .iter()
        .rev()
        .zip(b[prefix..].iter().rev())
        .take_while(|(x, y)| x == y)
        .count();
    let (mid_a, mid_b) = (&a[prefix..a.len() - suffix], &b[prefix..b.len() - suffix]);
    let mut out = Vec::with_capacity(a.len().max(b.len()) + 8);
    for (i, text) in a[..prefix].iter().enumerate() {
        out.push(DiffLine { change: Change::Same, old: Some(i + 1), new: Some(i + 1), text });
    }
    let script = myers(mid_a, mid_b, max_edits).unwrap_or_else(|| {
        let mut all = vec![Edit::Remove; mid_a.len()];
        all.extend(std::iter::repeat_n(Edit::Add, mid_b.len()));
        all
    });
    let (mut i, mut j) = (0, 0);
    for edit in script {
        match edit {
            Edit::Keep => {
                out.push(DiffLine {
                    change: Change::Same,
                    old: Some(prefix + i + 1),
                    new: Some(prefix + j + 1),
                    text: mid_a[i],
                });
                i += 1;
                j += 1;
            }
            Edit::Remove => {
                out.push(DiffLine { change: Change::Removed, old: Some(prefix + i + 1), new: None, text: mid_a[i] });
                i += 1;
            }
            Edit::Add => {
                out.push(DiffLine { change: Change::Added, old: None, new: Some(prefix + j + 1), text: mid_b[j] });
                j += 1;
            }
        }
    }
    for k in 0..suffix {
        let (i, j) = (a.len() - suffix + k, b.len() - suffix + k);
        out.push(DiffLine { change: Change::Same, old: Some(i + 1), new: Some(j + 1), text: a[i] });
    }
    out
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Edit {
    Keep,
    Remove,
    Add,
}

fn myers(a: &[&str], b: &[&str], max_edits: usize) -> Option<Vec<Edit>> {
    let (n, m) = (a.len() as isize, b.len() as isize);
    let limit = (a.len() + b.len()).min(max_edits) as isize;
    let offset = limit + 1;
    let mut v = vec![0isize; (2 * offset + 1) as usize];
    let mut trace: Vec<Vec<isize>> = Vec::new();
    let mut reached = None;
    for d in 0..=limit {
        let mut snapshot = Vec::with_capacity((2 * d + 1) as usize);
        for k in (-d..=d).step_by(2) {
            let down = k == -d || (k != d && v[(k - 1 + offset) as usize] < v[(k + 1 + offset) as usize]);
            let mut x = if down { v[(k + 1 + offset) as usize] } else { v[(k - 1 + offset) as usize] + 1 };
            let mut y = x - k;
            while x < n && y < m && a[x as usize] == b[y as usize] {
                x += 1;
                y += 1;
            }
            v[(k + offset) as usize] = x;
            if x >= n && y >= m {
                reached = Some(d);
            }
        }
        for k in (-d..=d).step_by(2) {
            snapshot.push(v[(k + offset) as usize]);
        }
        trace.push(snapshot);
        if reached.is_some() {
            break;
        }
    }
    let d_end = reached?;
    let at = |d: isize, k: isize, trace: &Vec<Vec<isize>>| trace[d as usize][((k + d) / 2) as usize];
    let mut edits = Vec::with_capacity(a.len() + b.len());
    let (mut x, mut y) = (n, m);
    for d in (1..=d_end).rev() {
        let k = x - y;
        let down = k == -d || (k != d && at(d - 1, k - 1, &trace) < at(d - 1, k + 1, &trace));
        let prev_k = if down { k + 1 } else { k - 1 };
        let prev_x = at(d - 1, prev_k, &trace);
        let prev_y = prev_x - prev_k;
        while x > prev_x && y > prev_y {
            edits.push(Edit::Keep);
            x -= 1;
            y -= 1;
        }
        edits.push(if down { Edit::Add } else { Edit::Remove });
        x = prev_x;
        y = prev_y;
    }
    while x > 0 && y > 0 {
        edits.push(Edit::Keep);
        x -= 1;
        y -= 1;
    }
    edits.reverse();
    Some(edits)
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Section<'a> {
    pub key: Option<&'a str>,
    pub first: usize,
    pub text: &'a str,
}

fn top_key(line: &str) -> Option<&str> {
    if line.starts_with([' ', '\t', '#', '-', '.', '}', ']']) || line.trim().is_empty() {
        return None;
    }
    let (key, _) = line.split_once(':')?;
    Some(key.trim().trim_matches(|c| c == '"' || c == '\''))
}

pub fn sections<'a>(path: &str, text: &'a str) -> Vec<Section<'a>> {
    if !(path.ends_with(".yaml") || path.ends_with(".yml")) {
        return vec![Section {
            key: None,
            first: 1,
            text: text.trim_end_matches(['\n', '\r']),
        }];
    }
    let mut out: Vec<Section<'_>> = Vec::new();
    let mut start = 0;
    let mut first = 1;
    let mut key = None;
    let mut offset = 0;
    for (n, line) in text.split_inclusive('\n').enumerate() {
        if let Some(next) = top_key(line.trim_end_matches(['\n', '\r'])) {
            if offset > start {
                out.push(Section {
                    key,
                    first,
                    text: text[start..offset].trim_end_matches(['\n', '\r']),
                });
            }
            start = offset;
            first = n + 1;
            key = Some(next);
        }
        offset += line.len();
    }
    if offset > start {
        out.push(Section {
            key,
            first,
            text: text[start..offset].trim_end_matches(['\n', '\r']),
        });
    }
    out
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Step<'a> {
    Key(&'a str),
    Index(usize),
}

fn steps(path: &str) -> Option<Vec<Step<'_>>> {
    let mut out = Vec::new();
    for part in path.split('.').filter(|part| !part.is_empty()) {
        let (name, mut rest) = match part.find('[') {
            Some(at) => (&part[..at], &part[at..]),
            None => (part, ""),
        };
        if !name.is_empty() {
            out.push(Step::Key(name));
        }
        while let Some(inner) = rest.strip_prefix('[') {
            let (index, after) = inner.split_once(']')?;
            out.push(Step::Index(index.parse().ok()?));
            rest = after;
        }
        if !rest.is_empty() {
            return None;
        }
    }
    Some(out)
}

#[derive(Debug, Clone, Copy)]
struct Line<'a> {
    indent: usize,
    dash: Option<usize>,
    column: usize,
    rest: &'a str,
}

impl<'a> Line<'a> {
    fn of(line: &'a str) -> Option<Self> {
        let body = line.trim_start();
        if body.is_empty() || body.starts_with('#') {
            return None;
        }
        let indent = line.len() - body.len();
        let (mut column, mut rest, mut dash) = (indent, body, None);
        while let Some(after) = rest.strip_prefix('-').filter(|a| a.is_empty() || a.starts_with(' ')) {
            dash.get_or_insert(column);
            let trimmed = after.trim_start();
            column += rest.len() - trimmed.len();
            rest = trimmed;
        }
        Some(Self {
            indent,
            dash,
            column,
            rest,
        })
    }

    fn key(&self) -> Option<&'a str> {
        let rest = self.rest;
        if let Some(quote) = rest.chars().next().filter(|c| matches!(c, '"' | '\'')) {
            let inner = &rest[1..];
            let (key, after) = inner.split_once(quote)?;
            return after.starts_with(':').then_some(key);
        }
        let (key, after) = rest.split_once(':')?;
        let bare = !key.is_empty() && !key.starts_with(['[', '{']);
        (bare && (after.is_empty() || after.starts_with([' ', '\t']))).then_some(key.trim_end())
    }

    fn start(&self) -> usize {
        self.dash.unwrap_or(self.indent)
    }
}

pub fn locate(text: &str, path: &str) -> Option<usize> {
    let lines: Vec<(usize, Line<'_>)> = text
        .lines()
        .enumerate()
        .filter_map(|(n, line)| Line::of(line).map(|line| (n, line)))
        .collect();
    let steps = steps(path)?;
    let (mut from, mut to, mut parent): (usize, usize, Option<usize>) = (0, lines.len(), None);
    let mut found: Option<usize> = None;
    for step in steps {
        let scope = &lines[from..to];
        let hit = match step {
            Step::Key(name) => {
                let right = |l: &Line<'_>| parent.is_none_or(|p| l.column > p) && l.key().is_some();
                let child = scope.iter().filter(|(_, l)| right(l)).map(|(_, l)| l.column).min();
                scope
                    .iter()
                    .position(|(_, l)| right(l) && Some(l.column) == child && l.key() == Some(name))
            }
            Step::Index(index) => {
                let level = scope
                    .iter()
                    .filter_map(|(_, l)| l.dash)
                    .filter(|&d| parent.is_none_or(|p| d >= p))
                    .min();
                scope
                    .iter()
                    .enumerate()
                    .filter(|(_, (_, l))| level.is_some() && l.dash == level)
                    .nth(index)
                    .map(|(at, _)| at)
            }
        };
        let Some(at) = hit else { break };
        let start = from + at;
        let (n, line) = lines[start];
        found = Some(n);
        let rest = &lines[start + 1..to];
        match step {
            Step::Key(_) => {
                let under = |l: &Line<'_>| {
                    l.start() > line.column || (l.dash.is_some() && l.start() == line.column)
                };
                from = start + 1;
                to = from + rest.iter().take_while(|(_, l)| under(l)).count();
                parent = Some(line.column);
            }
            Step::Index(_) => {
                let edge = line.start();
                from = start;
                to = start + 1 + rest.iter().take_while(|(_, l)| l.start() > edge).count();
                parent = Some(edge);
            }
        }
    }
    found.map(|n| n + 1)
}

#[cfg(test)]
mod tests {
    use super::*;

    const SEATS: &str = "\
seats:
  - id: Coordination
    prompt: omp/prompts/Coordination.md
    rights: [draft, vote]
  - id: ClaudeHigh
    rights: [vote]
  - id: Argon
    model: futureppo-pool/minimax-m3.1-flash
    rights: [vote, approve]
";

    #[test]
    fn a_changed_line_is_a_removal_then_an_addition() {
        let new = SEATS.replace("model: futureppo-pool/minimax-m3.1-flash", "model: futureppo-pool/grok-4.7");
        let lines = diff(SEATS, &new);
        let changed: Vec<_> = lines.iter().filter(|l| l.change != Change::Same).collect();
        assert_eq!(changed.len(), 2);
        assert_eq!(changed[0].change, Change::Removed);
        assert_eq!(changed[0].old, Some(8));
        assert_eq!(changed[1].change, Change::Added);
        assert_eq!(changed[1].new, Some(8));
        assert_eq!(changed[1].text, "    model: futureppo-pool/grok-4.7");
        assert_eq!(lines.len(), SEATS.lines().count() + 1);
    }

    #[test]
    fn additions_and_removals_keep_both_numberings() {
        let lines = diff("a\nb\nc\n", "a\nx\nc\nd\n");
        let shape: Vec<_> = lines.iter().map(|l| (l.change, l.old, l.new, l.text)).collect();
        assert_eq!(
            shape,
            vec![
                (Change::Same, Some(1), Some(1), "a"),
                (Change::Removed, Some(2), None, "b"),
                (Change::Added, None, Some(2), "x"),
                (Change::Same, Some(3), Some(3), "c"),
                (Change::Added, None, Some(4), "d"),
            ]
        );
        assert!(diff("same\n", "same\n").iter().all(|l| l.change == Change::Same));
    }

    #[test]
    fn sections_start_at_each_top_level_key() {
        let text = "# head\nagenda:\n  repo: a/b\ncode: []\ndesign:\n  - a/c\n";
        let parts = sections("shared/repos.yaml", text);
        let keys: Vec<_> = parts.iter().map(|s| (s.key, s.first)).collect();
        assert_eq!(keys, vec![(None, 1), (Some("agenda"), 2), (Some("code"), 4), (Some("design"), 5)]);
        assert_eq!(parts[1].text, "agenda:\n  repo: a/b");
        assert_eq!(parts[3].text, "design:\n  - a/c");
        assert_eq!(sections("a.yaml", "# just text\n").len(), 1);
        assert_eq!(sections("meerkat/theme.json", "{\n  \"a\": 1\n}\n").len(), 1);
    }

    #[test]
    fn markdown_with_colons_is_one_section() {
        let prompt = "# Role\nGoal: decide.\nNote: keep it short.\n";
        let parts = sections("council/omp/prompts/Argon.md", prompt);
        assert_eq!(parts.len(), 1);
        assert_eq!(parts[0].key, None);
    }

    #[test]
    fn the_diff_is_minimal_and_bounded() {
        let old: String = (0..5000).map(|n| format!("line {n}\n")).collect();
        let new = old.replace("line 2500\n", "line 2500 changed\n").replace("line 10\n", "");
        let lines = diff(&old, &new);
        let changed: Vec<_> = lines.iter().filter(|l| l.change != Change::Same).collect();
        assert_eq!(changed.len(), 3);
        assert_eq!(lines.iter().filter(|l| l.change == Change::Same).count(), 4998);
        let wild_old: String = (0..400).map(|n| format!("a{n}\n")).collect();
        let wild_new: String = (0..400).map(|n| format!("b{n}\n")).collect();
        let capped = diff_bounded(&wild_old, &wild_new, 10);
        assert_eq!(capped.iter().filter(|l| l.change == Change::Removed).count(), 400);
        assert_eq!(capped.iter().filter(|l| l.change == Change::Added).count(), 400);
        assert_eq!(capped.len(), 800);
    }

    #[test]
    fn myers_matches_known_scripts() {
        let lines = diff("a\nb\nc\na\nb\nb\na\n", "c\nb\na\nb\na\nc\n");
        let removed = lines.iter().filter(|l| l.change == Change::Removed).count();
        let added = lines.iter().filter(|l| l.change == Change::Added).count();
        assert_eq!(removed + added, 5);
        let rebuilt_old: Vec<_> = lines.iter().filter(|l| l.change != Change::Added).map(|l| l.text).collect();
        let rebuilt_new: Vec<_> = lines.iter().filter(|l| l.change != Change::Removed).map(|l| l.text).collect();
        assert_eq!(rebuilt_old.join("\n"), "a\nb\nc\na\nb\nb\na");
        assert_eq!(rebuilt_new.join("\n"), "c\nb\na\nb\na\nc");
    }

    #[test]
    fn a_key_path_points_at_its_line() {
        assert_eq!(locate(SEATS, "seats"), Some(1));
        assert_eq!(locate(SEATS, "seats[0]"), Some(2));
        assert_eq!(locate(SEATS, "seats[1].id"), Some(5));
        assert_eq!(locate(SEATS, "seats[2].model"), Some(8));
        assert_eq!(locate(SEATS, "seats[2].rights[1]"), Some(9));
        assert_eq!(locate(SEATS, "seats[2].tools"), Some(7));
        assert_eq!(locate(SEATS, "nothing"), None);
    }

    #[test]
    fn nested_mappings_and_json_locate_too() {
        let repos = "agenda:\n  repo: a/b\n  project: { owner: o, number: 1 }\ncode: []\nbogus: 1\n";
        assert_eq!(locate(repos, "agenda.project"), Some(3));
        assert_eq!(locate(repos, "bogus"), Some(5));
        let json = "{\n  \"cssVars\": {\n    \"light\": {\n      \"ok\": \"#000000\",\n      \"ok-text\": \"#111111\"\n    }\n  }\n}\n";
        assert_eq!(locate(json, "cssVars.light.ok-text"), Some(5));
        let items_at_key_column = "seats:\n- id: A\n  model: m\n- id: B\n  model: n\n";
        assert_eq!(locate(items_at_key_column, "seats[1].model"), Some(5));
    }
}
