# Demo of llm-filesystem v1.1.2. Re-render with: vhs docs/demo/llm-filesystem.tape
# Needs llm-filesystem on PATH, plus vhs, ttyd and ffmpeg.
Output docs/demo/llm-filesystem.gif

Set Shell "bash"
Set FontFamily "JetBrains Mono"
Set FontSize 18
Set Width 1000
Set Height 620
Set Padding 24
Set MarginFill "#1e1e2e"
Set BorderRadius 8
Set Theme "Catppuccin Mocha"
Set TypingSpeed 30ms
Set PlaybackSpeed 1.5

# Fixture, built off camera.
Hide
Type "rm -rf /tmp/demo && mkdir -p /tmp/demo/src && cd /tmp/demo && printf 'package main\n\nfunc main() {}\n' > src/main.go && echo '# demo' > README.md && export PS1='llm-filesystem demo $ ' && clear"
Enter
Show

Type "llm-filesystem --version"
Enter
Sleep 2s

Type "llm-filesystem read-file --path README.md"
Enter
Sleep 3s

Type "llm-filesystem search-code --pattern main --path ."
Enter
Sleep 4s

Type "llm-filesystem list-directory --path ."
Enter
Sleep 5s
