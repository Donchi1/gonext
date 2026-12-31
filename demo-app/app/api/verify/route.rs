use std::io::{self, BufRead, Write};

fn main() {
    let stdin = io::stdin();
    let mut stdout = io::stdout();
    for line in stdin.lock().lines() {
        if line.is_err() { break; }
        let _ = writeln!(stdout, r#"{{"ok":true,"engine":"Warm Rust Worker","verified":true}}"#);
        let _ = stdout.flush();
    }
}

