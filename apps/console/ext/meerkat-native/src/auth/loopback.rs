use serde::Serialize;
use ts_rs::TS;
use url::{Host, Url};

use crate::env::Lang;

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Redirect {
    pub port: u16,
    pub path: String,
    pub state: String,
}

pub fn redirect_of(auth_url: &str) -> Option<Redirect> {
    let auth = Url::parse(auth_url).ok()?;
    let param = |name: &str| auth.query_pairs().find(|(key, _)| key == name).map(|(_, value)| value.into_owned());
    let redirect = Url::parse(&param("redirect_uri")?).ok()?;
    if redirect.scheme() != "http" || !redirect.username().is_empty() || redirect.password().is_some() {
        return None;
    }
    match redirect.host()? {
        Host::Domain("localhost") => {}
        Host::Ipv4(ip) if ip.octets() == [127, 0, 0, 1] => {}
        Host::Ipv6(ip) if ip.is_loopback() => {}
        Host::Domain(_) | Host::Ipv4(_) | Host::Ipv6(_) => return None,
    }
    let port = redirect.port_or_known_default().filter(|port| *port != 0)?;
    let path = match redirect.path() {
        "" => "/".to_owned(),
        path => path.to_owned(),
    };
    Some(Redirect { port, path, state: param("state").unwrap_or_default() })
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum CatcherView {
    Manual,
    Listening { port: u16 },
    Busy { port: u16 },
    Unavailable { port: u16, error: String },
}

crate::js_out!(CatcherView);

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum PageOutcome {
    SignedIn,
    Received,
    Failed(String),
}

fn escape(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for c in text.chars() {
        match c {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&quot;"),
            '\'' => out.push_str("&#39;"),
            c => out.push(c),
        }
    }
    out
}

pub fn page(lang: Lang, outcome: &PageOutcome) -> String {
    let (html_lang, title, body) = match (lang, outcome) {
        (Lang::Zh, PageOutcome::SignedIn) => ("zh", "已登录 Meerkat".to_owned(), "可以关闭此标签页，回到 Meerkat 控制台。".to_owned()),
        (Lang::En, PageOutcome::SignedIn) => ("en", "Signed in to Meerkat".to_owned(), "You may close this tab and return to the Meerkat console.".to_owned()),
        (Lang::Zh, PageOutcome::Received) => ("zh", "Meerkat 已收到登录".to_owned(), "登录仍在守护进程上完成，可以关闭此标签页，在 Meerkat 控制台查看结果。".to_owned()),
        (Lang::En, PageOutcome::Received) => ("en", "Meerkat received the sign-in".to_owned(), "The daemon is still finishing it; you may close this tab and follow it in the Meerkat console.".to_owned()),
        (Lang::Zh, PageOutcome::Failed(why)) => ("zh", "Meerkat 未能完成登录".to_owned(), format!("{}。请回到 Meerkat 控制台重试。", escape(why))),
        (Lang::En, PageOutcome::Failed(why)) => ("en", "Meerkat could not finish signing in".to_owned(), format!("{}. Return to the Meerkat console to try again.", escape(why))),
    };
    let mark = match outcome {
        PageOutcome::SignedIn => "#12805c",
        PageOutcome::Received => "#0a66e4",
        PageOutcome::Failed(_) => "#d93036",
    };
    let headline = match (lang, outcome) {
        (Lang::Zh, PageOutcome::SignedIn) => "已登录 Meerkat — 可以关闭此标签页",
        (Lang::En, PageOutcome::SignedIn) => "Signed in to Meerkat — you may close this tab",
        (Lang::Zh, PageOutcome::Received) => "Meerkat 已收到登录 — 可以关闭此标签页",
        (Lang::En, PageOutcome::Received) => "Meerkat received the sign-in — you may close this tab",
        (Lang::Zh, PageOutcome::Failed(_)) => "Meerkat 未能完成登录",
        (Lang::En, PageOutcome::Failed(_)) => "Meerkat could not finish signing in",
    };
    format!(
        "<!doctype html><html lang=\"{html_lang}\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>{title}</title><style>:root{{color-scheme:light dark}}body{{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;font:15px/1.5 system-ui,-apple-system,\"PingFang SC\",sans-serif;background:Canvas;color:CanvasText}}main{{max-width:420px;padding:32px;border:1px solid color-mix(in srgb,CanvasText 14%,transparent);border-radius:12px}}h1{{margin:0 0 8px;font-size:17px;font-weight:600;display:flex;gap:10px;align-items:center}}i{{width:10px;height:10px;border-radius:50%;background:{mark};flex:none}}p{{margin:0;color:color-mix(in srgb,CanvasText 62%,transparent)}}</style></head><body><main><h1><i></i>{headline}</h1><p>{body}</p></main></body></html>"
    )
}

#[cfg(not(target_arch = "wasm32"))]
mod native {
    use std::{
        collections::BTreeMap,
        io::{ErrorKind, Read, Write},
        net::{Ipv4Addr, Ipv6Addr, TcpListener, TcpStream},
        sync::{
            Arc,
            atomic::{AtomicBool, Ordering},
        },
        time::{Duration, Instant},
    };

    use url::Url;

    use super::{CatcherView, Redirect};

    const IDLE: Duration = Duration::from_millis(20);
    const IO_TIMEOUT: Duration = Duration::from_secs(3);
    const MAX_HEAD: usize = 16 << 10;

    #[derive(Debug)]
    pub struct Listener {
        sockets: Vec<TcpListener>,
        redirect: Redirect,
        stop: Arc<AtomicBool>,
    }

    #[derive(Debug)]
    pub enum Bound {
        Listening(Listener),
        Busy,
        Unavailable(String),
    }

    pub fn bind(redirect: Redirect) -> Bound {
        let v4 = match TcpListener::bind((Ipv4Addr::LOCALHOST, redirect.port)) {
            Ok(socket) => socket,
            Err(error) if error.kind() == ErrorKind::AddrInUse => return Bound::Busy,
            Err(error) => return Bound::Unavailable(error.to_string()),
        };
        let mut sockets = vec![v4];
        sockets.extend(TcpListener::bind((Ipv6Addr::LOCALHOST, redirect.port)).ok());
        for socket in &sockets {
            if let Err(error) = socket.set_nonblocking(true) {
                return Bound::Unavailable(error.to_string());
            }
        }
        Bound::Listening(Listener { sockets, redirect, stop: Arc::new(AtomicBool::new(false)) })
    }

    #[derive(Debug)]
    pub struct Reply(TcpStream);

    impl Reply {
        pub fn send(mut self, html: &str) {
            let head = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n",
                html.len()
            );
            let _ = self.0.write_all(head.as_bytes()).and_then(|()| self.0.write_all(html.as_bytes()));
            let _ = self.0.flush();
            let _ = self.0.shutdown(std::net::Shutdown::Both);
        }
    }

    #[derive(Debug)]
    pub enum Caught {
        Callback { url: String, reply: Reply },
        Stopped,
        TimedOut,
    }

    fn head(stream: &mut TcpStream) -> Option<String> {
        let mut buf = Vec::with_capacity(1024);
        let mut chunk = [0u8; 1024];
        while !buf.windows(4).any(|w| w == b"\r\n\r\n") {
            if buf.len() > MAX_HEAD {
                return None;
            }
            match stream.read(&mut chunk) {
                Ok(0) => break,
                Ok(n) => buf.extend_from_slice(&chunk[..n]),
                Err(_) => return None,
            }
        }
        String::from_utf8(buf).ok()
    }

    fn refuse(mut stream: TcpStream) {
        let body = "<!doctype html><title>Meerkat</title><p>This is not the Meerkat sign-in callback.</p>";
        let response = format!(
            "HTTP/1.1 404 Not Found\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
            body.len()
        );
        let _ = stream.write_all(response.as_bytes());
        let _ = stream.shutdown(std::net::Shutdown::Both);
    }

    impl Listener {
        pub fn port(&self) -> u16 {
            self.redirect.port
        }

        pub fn stopper(&self) -> Arc<AtomicBool> {
            self.stop.clone()
        }

        fn matches(&self, url: &Url) -> bool {
            let query = |name: &str| url.query_pairs().find(|(key, _)| key == name).map(|(_, value)| value.into_owned());
            url.path() == self.redirect.path
                && (self.redirect.state.is_empty() || query("state").as_deref() == Some(self.redirect.state.as_str()))
                && (query("code").is_some_and(|c| !c.is_empty()) || query("error").is_some_and(|e| !e.is_empty()))
        }

        fn serve(&self, mut stream: TcpStream) -> Option<Caught> {
            let _ = stream.set_nonblocking(false);
            let _ = stream.set_read_timeout(Some(IO_TIMEOUT));
            let _ = stream.set_write_timeout(Some(IO_TIMEOUT));
            let Some(head) = head(&mut stream) else {
                refuse(stream);
                return None;
            };
            let mut line = head.lines().next().unwrap_or_default().split(' ');
            let (method, target) = (line.next().unwrap_or_default(), line.next().unwrap_or_default());
            let url = target
                .starts_with('/')
                .then(|| Url::parse(&format!("http://localhost:{}{target}", self.redirect.port)).ok())
                .flatten();
            match url {
                Some(url) if method == "GET" && self.matches(&url) => Some(Caught::Callback { url: url.to_string(), reply: Reply(stream) }),
                Some(_) | None => {
                    refuse(stream);
                    None
                }
            }
        }

        pub fn wait(self, deadline: Instant) -> Caught {
            loop {
                if self.stop.load(Ordering::SeqCst) {
                    return Caught::Stopped;
                }
                if Instant::now() >= deadline {
                    return Caught::TimedOut;
                }
                let mut idle = true;
                for socket in &self.sockets {
                    if let Ok((stream, _)) = socket.accept() {
                        idle = false;
                        if let Some(caught) = self.serve(stream) {
                            return caught;
                        }
                    }
                }
                if idle {
                    std::thread::sleep(IDLE);
                }
            }
        }
    }

    #[derive(Debug)]
    enum Slot {
        Armed(Listener, Instant),
        Waiting(Arc<AtomicBool>, u16),
    }

    #[derive(Debug, Default)]
    pub struct Catches(BTreeMap<String, Slot>);

    impl Catches {
        pub fn arm(&mut self, flow: &str, redirect: Redirect, ttl: Duration) -> CatcherView {
            self.disarm(flow);
            let port = redirect.port;
            match bind(redirect) {
                Bound::Listening(listener) => {
                    self.0.insert(flow.to_owned(), Slot::Armed(listener, Instant::now() + ttl));
                    CatcherView::Listening { port }
                }
                Bound::Busy => CatcherView::Busy { port },
                Bound::Unavailable(error) => CatcherView::Unavailable { port, error },
            }
        }

        pub fn view(&self, flow: &str) -> CatcherView {
            match self.0.get(flow) {
                Some(Slot::Armed(listener, _)) => CatcherView::Listening { port: listener.port() },
                Some(Slot::Waiting(_, port)) => CatcherView::Listening { port: *port },
                None => CatcherView::Manual,
            }
        }

        pub fn take(&mut self, flow: &str) -> Option<(Listener, Instant)> {
            match self.0.remove(flow)? {
                Slot::Armed(listener, deadline) => {
                    self.0.insert(flow.to_owned(), Slot::Waiting(listener.stopper(), listener.port()));
                    Some((listener, deadline))
                }
                waiting @ Slot::Waiting(..) => {
                    self.0.insert(flow.to_owned(), waiting);
                    None
                }
            }
        }

        pub fn disarm(&mut self, flow: &str) {
            match self.0.remove(flow) {
                Some(Slot::Waiting(stop, _)) => stop.store(true, Ordering::SeqCst),
                Some(Slot::Armed(listener, _)) => drop(listener),
                None => {}
            }
        }

        pub fn finished(&mut self, flow: &str) {
            if let Some(Slot::Waiting(..)) = self.0.get(flow) {
                self.0.remove(flow);
            }
        }
    }

    #[cfg(test)]
    mod tests {
        use std::{
            io::{Read, Write},
            net::{TcpListener, TcpStream},
            thread,
            time::{Duration, Instant},
        };

        use super::*;
        use crate::{
            auth::loopback::{PageOutcome, page},
            env::Lang,
        };

        fn free_port() -> u16 {
            TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).unwrap().local_addr().unwrap().port()
        }

        fn redirect(port: u16) -> Redirect {
            Redirect { port, path: "/callback".into(), state: "st-1".into() }
        }

        fn get(port: u16, target: &str) -> String {
            let mut stream = TcpStream::connect((Ipv4Addr::LOCALHOST, port)).unwrap();
            stream.set_read_timeout(Some(Duration::from_secs(5))).unwrap();
            write!(stream, "GET {target} HTTP/1.1\r\nHost: localhost:{port}\r\nUser-Agent: test\r\n\r\n").unwrap();
            let mut answer = String::new();
            stream.read_to_string(&mut answer).unwrap();
            answer
        }

        #[test]
        fn a_real_browser_round_trip_is_caught_once_and_answered_with_the_page() {
            let port = free_port();
            let Bound::Listening(listener) = bind(redirect(port)) else { panic!("port {port} should be free") };
            let waiter = thread::spawn(move || listener.wait(Instant::now() + Duration::from_secs(10)));
            let stray = get(port, "/favicon.ico");
            assert!(stray.starts_with("HTTP/1.1 404"), "{stray}");
            let wrong_state = get(port, "/callback?code=abc&state=other");
            assert!(wrong_state.starts_with("HTTP/1.1 404"), "{wrong_state}");
            let browser = thread::spawn(move || get(port, "/callback?code=abc&state=st-1&scope=x%20y"));
            let Caught::Callback { url, reply } = waiter.join().unwrap() else { panic!("expected the callback") };
            assert_eq!(url, format!("http://localhost:{port}/callback?code=abc&state=st-1&scope=x%20y"));
            reply.send(&page(Lang::En, &PageOutcome::SignedIn));
            let shown = browser.join().unwrap();
            assert!(shown.starts_with("HTTP/1.1 200 OK"), "{shown}");
            assert!(shown.contains("Signed in to Meerkat — you may close this tab"), "{shown}");
            TcpListener::bind((Ipv4Addr::LOCALHOST, port)).expect("the catcher closed its port");
        }

        #[test]
        fn a_callback_error_is_caught_too() {
            let port = free_port();
            let Bound::Listening(listener) = bind(redirect(port)) else { panic!() };
            let waiter = thread::spawn(move || listener.wait(Instant::now() + Duration::from_secs(10)));
            let browser = thread::spawn(move || get(port, "/callback?error=access_denied&state=st-1"));
            let Caught::Callback { url, reply } = waiter.join().unwrap() else { panic!() };
            assert!(url.ends_with("/callback?error=access_denied&state=st-1"));
            reply.send(&page(Lang::Zh, &PageOutcome::Failed("Authorization failed: <access_denied>".into())));
            let shown = browser.join().unwrap();
            assert!(shown.contains("Meerkat 未能完成登录"), "{shown}");
            assert!(shown.contains("&lt;access_denied&gt;"), "{shown}");
        }

        #[test]
        fn a_busy_port_degrades_to_manual_paste() {
            let held = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).unwrap();
            let port = held.local_addr().unwrap().port();
            assert!(matches!(bind(redirect(port)), Bound::Busy));
            let mut catches = Catches::default();
            assert_eq!(catches.arm("f1", redirect(port), Duration::from_secs(60)), CatcherView::Busy { port });
            assert_eq!(catches.view("f1"), CatcherView::Manual);
            assert!(catches.take("f1").is_none());
        }

        #[test]
        fn cancel_and_expiry_close_the_listener() {
            let port = free_port();
            let mut catches = Catches::default();
            assert_eq!(catches.arm("f1", redirect(port), Duration::from_secs(30)), CatcherView::Listening { port });
            let (listener, deadline) = catches.take("f1").unwrap();
            assert!(deadline > Instant::now() + Duration::from_secs(20));
            assert!(catches.take("f1").is_none());
            assert_eq!(catches.view("f1"), CatcherView::Listening { port });
            let waiter = thread::spawn(move || listener.wait(deadline));
            let started = Instant::now();
            catches.disarm("f1");
            assert!(matches!(waiter.join().unwrap(), Caught::Stopped));
            assert!(started.elapsed() < Duration::from_secs(5));
            assert_eq!(catches.view("f1"), CatcherView::Manual);
            TcpListener::bind((Ipv4Addr::LOCALHOST, port)).expect("a cancelled catcher frees its port");

            let Bound::Listening(late) = bind(redirect(port)) else { panic!() };
            assert!(matches!(late.wait(Instant::now()), Caught::TimedOut));
            TcpListener::bind((Ipv4Addr::LOCALHOST, port)).expect("an expired catcher frees its port");

            assert_eq!(catches.arm("f2", redirect(port), Duration::from_secs(30)), CatcherView::Listening { port });
            catches.disarm("f2");
            TcpListener::bind((Ipv4Addr::LOCALHOST, port)).expect("a disarmed catcher frees its port");
        }
    }
}

#[cfg(not(target_arch = "wasm32"))]
pub use native::{Caught, Catches, Listener};

#[cfg(target_arch = "wasm32")]
#[derive(Debug, Default)]
pub struct Catches;

#[cfg(target_arch = "wasm32")]
impl Catches {
    pub fn arm(&mut self, _flow: &str, _redirect: Redirect, _ttl: std::time::Duration) -> CatcherView {
        CatcherView::Manual
    }

    pub fn view(&self, _flow: &str) -> CatcherView {
        CatcherView::Manual
    }

    pub fn disarm(&mut self, _flow: &str) {}

    pub fn finished(&mut self, _flow: &str) {}
}

#[cfg(test)]
mod tests {
    use super::*;

    fn auth(redirect: &str) -> String {
        Url::parse_with_params("https://auth.example.com/oauth/authorize", &[("client_id", "c"), ("redirect_uri", redirect), ("state", "s-9")])
            .unwrap()
            .to_string()
    }

    #[test]
    fn loopback_redirects_name_their_port_path_and_state() {
        assert_eq!(redirect_of(&auth("http://localhost:54545/callback")), Some(Redirect { port: 54545, path: "/callback".into(), state: "s-9".into() }));
        assert_eq!(redirect_of(&auth("http://127.0.0.1:1455/auth/callback")).map(|r| (r.port, r.path)), Some((1455, "/auth/callback".into())));
        assert_eq!(redirect_of(&auth("http://[::1]:8085")).map(|r| (r.port, r.path)), Some((8085, "/".into())));
        assert_eq!(redirect_of(&auth("http://localhost/cb")).map(|r| r.port), Some(80));
    }

    #[test]
    fn other_redirects_are_not_caught() {
        for redirect in ["https://localhost:1/cb", "http://example.com:1/cb", "http://user@localhost:1/cb", "http://127.0.0.2:1/cb", "urn:ietf:wg:oauth:2.0:oob"] {
            assert_eq!(redirect_of(&auth(redirect)), None, "{redirect}");
        }
        assert_eq!(redirect_of("https://github.com/login/device"), None);
        assert_eq!(redirect_of("not a url"), None);
    }

    #[test]
    fn the_page_escapes_the_reason() {
        let html = page(Lang::En, &PageOutcome::Failed("<script>x</script>".into()));
        assert!(html.contains("&lt;script&gt;x&lt;/script&gt;"));
        assert!(!html.contains("<script>"));
        assert!(page(Lang::Zh, &PageOutcome::SignedIn).contains("已登录 Meerkat"));
    }
}
