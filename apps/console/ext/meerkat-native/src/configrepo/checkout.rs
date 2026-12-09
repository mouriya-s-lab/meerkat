use std::{
    path::{Path, PathBuf},
    process::Command,
    sync::Mutex,
};

use nsh_core::prelude::blocking;

use crate::failure::Failure;

static GIT: Mutex<()> = Mutex::new(());

pub const REMOTE: &str = "origin";

fn command(dir: &Path, args: &[&str]) -> Command {
    let mut command = Command::new("git");
    command
        .arg("-C")
        .arg(dir)
        .args(args)
        .env("GIT_TERMINAL_PROMPT", "0")
        .env("GIT_ASKPASS", "")
        .env("SSH_ASKPASS", "")
        .env("GCM_INTERACTIVE", "never")
        .stdin(std::process::Stdio::null());
    command
}

fn git(dir: &Path, args: &[&str]) -> Result<String, String> {
    let output = command(dir, args)
        .output()
        .map_err(|error| format!("git {}: {error}", args.join(" ")))?;
    if output.status.success() {
        Ok(String::from_utf8_lossy(&output.stdout).trim().to_owned())
    } else {
        let stderr = String::from_utf8_lossy(&output.stderr);
        Err(format!("git {}: {}", args.join(" "), stderr.trim()))
    }
}

fn serialized<R>(f: impl FnOnce() -> R) -> R {
    let _held = GIT.lock().unwrap_or_else(|poisoned| poisoned.into_inner());
    f()
}

pub fn behind_now(dir: &Path, branch: &str) -> Result<u32, String> {
    serialized(|| {
        git(dir, &["fetch", REMOTE, branch])?;
        let count = git(dir, &["rev-list", "--count", &format!("HEAD..{REMOTE}/{branch}")])?;
        count.parse().map_err(|_| format!("git rev-list --count: {count:?}"))
    })
}

pub fn pull_now(dir: &Path, branch: &str) -> Result<(), String> {
    serialized(|| git(dir, &["pull", "--ff-only", REMOTE, branch]).map(drop))
}

pub async fn behind(dir: PathBuf, branch: String) -> Result<u32, Failure> {
    blocking(move || behind_now(&dir, &branch))
        .await
        .map_err(|error| Failure::Said(error.to_string()))?
        .map_err(Failure::Said)
}

pub async fn pull(dir: PathBuf, branch: String) -> Result<(), Failure> {
    blocking(move || pull_now(&dir, &branch))
        .await
        .map_err(|error| Failure::Said(error.to_string()))?
        .map_err(Failure::Said)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn run(dir: &Path, args: &[&str]) {
        let status = Command::new("git").arg("-C").arg(dir).args(args).status().unwrap();
        assert!(status.success(), "git {args:?}");
    }

    fn scratch(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!("meerkat-checkout-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn pull_names_remote_and_branch_and_counts_behind() {
        let root = scratch("pull");
        let upstream = root.join("upstream");
        std::fs::create_dir_all(&upstream).unwrap();
        run(&upstream, &["init", "-q", "-b", "config"]);
        run(&upstream, &["-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "one"]);
        let clone = root.join("clone");
        run(&root, &["clone", "-q", "--branch", "config", upstream.to_str().unwrap(), clone.to_str().unwrap()]);
        run(&clone, &["checkout", "-q", "-b", "local"]);
        run(&upstream, &["-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "two"]);
        assert_eq!(behind_now(&clone, "config"), Ok(1));
        pull_now(&clone, "config").unwrap();
        assert_eq!(behind_now(&clone, "config"), Ok(0));
        assert!(pull_now(&clone, "no-such-branch").is_err());
        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn git_operations_on_a_checkout_never_overlap() {
        use std::sync::{
            Arc,
            atomic::{AtomicBool, AtomicUsize, Ordering},
        };
        let busy = Arc::new(AtomicBool::new(false));
        let entered = Arc::new(AtomicUsize::new(0));
        let workers: Vec<_> = (0..2)
            .map(|_| {
                let busy = busy.clone();
                let entered = entered.clone();
                std::thread::spawn(move || {
                    for _ in 0..50 {
                        serialized(|| {
                            assert!(!busy.swap(true, Ordering::SeqCst), "two git operations overlapped");
                            entered.fetch_add(1, Ordering::SeqCst);
                            std::thread::sleep(std::time::Duration::from_micros(200));
                            busy.store(false, Ordering::SeqCst);
                        });
                    }
                })
            })
            .collect();
        for worker in workers {
            worker.join().unwrap();
        }
        assert_eq!(entered.load(Ordering::SeqCst), 100);
    }
}
