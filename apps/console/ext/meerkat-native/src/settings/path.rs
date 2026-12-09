use std::fmt;

#[derive(Debug, Clone, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub enum Seg {
    Key(String),
    Index(usize),
}

#[derive(Debug, Clone, PartialEq, Eq, PartialOrd, Ord, Hash, Default)]
pub struct KeyPath(pub Vec<Seg>);

fn index_token(s: &str) -> Option<usize> {
    if s.starts_with('0') && s != "0" || !s.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    s.parse().ok()
}

impl KeyPath {
    pub fn root() -> Self {
        Self::default()
    }

    pub fn parse(text: &str) -> Self {
        if let Some(pointer) = text.strip_prefix('/') {
            return Self(
                pointer
                    .split('/')
                    .map(|token| {
                        index_token(token).map(Seg::Index).unwrap_or_else(|| {
                            Seg::Key(token.replace("~1", "/").replace("~0", "~"))
                        })
                    })
                    .collect(),
            );
        }
        let mut text = text.strip_prefix("$.").unwrap_or(text);
        let mut parts = Vec::new();
        while !text.is_empty() {
            if let Some(rest) = text.strip_prefix('.') {
                text = rest;
                continue;
            }
            if let Some(rest) = text.strip_prefix('[') {
                if rest.starts_with('"') {
                    let mut strings =
                        serde_json::Deserializer::from_str(rest).into_iter::<String>();
                    if let Some(Ok(s)) = strings.next()
                        && let Some(tail) = rest[strings.byte_offset()..].strip_prefix(']')
                    {
                        parts.push(Seg::Key(s));
                        text = tail;
                        continue;
                    }
                } else if let Some((token, tail)) = rest.split_once(']')
                    && let Some(i) = index_token(token)
                {
                    parts.push(Seg::Index(i));
                    text = tail;
                    continue;
                }
                parts.push(Seg::Key(text.to_owned()));
                break;
            }
            let n = text.find(['.', '[']).unwrap_or(text.len());
            parts.push(Seg::Key(text[..n].to_owned()));
            text = &text[n..];
        }
        Self(parts)
    }

    pub fn key(&self, key: &str) -> Self {
        let mut path = self.clone();
        path.0.push(Seg::Key(key.to_owned()));
        path
    }
    pub fn index(&self, i: usize) -> Self {
        let mut path = self.clone();
        path.0.push(Seg::Index(i));
        path
    }
    pub fn join(&self, rel: &Self) -> Self {
        Self([self.segs(), rel.segs()].concat())
    }
    pub fn parent(&self) -> Option<(Self, Seg)> {
        self.0
            .split_last()
            .map(|(last, parent)| (Self(parent.to_vec()), last.clone()))
    }
    pub fn covers(&self, other: &Self) -> bool {
        self.0.len() <= other.0.len()
            && self.0.iter().zip(&other.0).all(|(a, b)| match (a, b) {
                (Seg::Index(i), Seg::Key(k)) | (Seg::Key(k), Seg::Index(i)) => {
                    index_token(k) == Some(*i)
                }
                _ => a == b,
            })
    }
    pub fn segs(&self) -> &[Seg] {
        &self.0
    }
}

impl fmt::Display for KeyPath {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        for (i, seg) in self.0.iter().enumerate() {
            match seg {
                Seg::Index(n) => write!(f, "[{n}]")?,
                Seg::Key(k)
                    if k.is_empty()
                        || k.contains(['.', '[', ']', '"'])
                        || i == 0 && (k.starts_with('/') || k == "$" && self.0.len() > 1) =>
                {
                    write!(f, "[{}]", serde_json::to_string(k).map_err(|_| fmt::Error)?)?
                }
                Seg::Key(k) => {
                    if i != 0 {
                        f.write_str(".")?;
                    }
                    f.write_str(k)?;
                }
            }
        }
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn canonical_round_trips() {
        for text in [
            "",
            "targets.web.council",
            "seats[2].rights[1]",
            "config.readers.council/",
            r#"["a.b"]"#,
            r#"x["a\"b\\c"][0][""]"#,
        ] {
            assert_eq!(KeyPath::parse(text).to_string(), text);
        }
        assert_eq!(KeyPath::parse(r#"["a.b"]"#), KeyPath::root().key("a.b"));
        assert_eq!(KeyPath::parse(""), KeyPath::root());
    }
    #[test]
    fn aliases_and_ancestry() {
        let seats = KeyPath::root().key("seats");
        let path = seats.index(2).key("rights");
        for alias in [".seats[2].rights", "$.seats[2].rights", "/seats/2/rights"] {
            assert_eq!(KeyPath::parse(alias), path);
        }
        let dotted = KeyPath::parse("seats.2");
        assert_eq!(dotted, seats.key("2"));
        assert!(dotted.covers(&path));
        assert!(seats.index(2).covers(&dotted));
        assert!(!path.covers(&seats));
        assert!(!seats.index(2).covers(&seats.key("02")));
        assert!(KeyPath::root().covers(&path));
        assert_eq!(
            path.parent(),
            Some((seats.index(2), Seg::Key("rights".into())))
        );
        assert_eq!(seats.join(&KeyPath::parse("[2].rights")), path);
    }
}
