package main

import "fmt"

const commandWords = "cron ci ssh sudo systemd record explain env diff summary list show clean completion version help"
const runWords = "--yes --list --json --input --timeout --max-runs"

var completions = map[string]string{
	"bash": `_whynot() {
  local cur=${COMP_WORDS[COMP_CWORD]} words i
  # After -- comes a command, with options of its own.
  for ((i = 2; i < COMP_CWORD; i++)); do
    if [ "${COMP_WORDS[i]}" = -- ]; then COMPREPLY=(); return; fi
  done
  if [ "$COMP_CWORD" = 1 ]; then
    words="` + commandWords + `"
  else
    case ${COMP_WORDS[1]} in
      cron|ci|ssh|sudo|systemd) words="` + runWords + ` -c --help" ;;
      explain) words="` + runWords + ` --help" ;;
      record) words="-o -c --help" ;;
      env) words="-o --help" ;;
      clean) words="--older-than --help" ;;
      summary) words="--setup --exit --clue-file --help" ;;
      show) words="--help" ;;
      diff|list) words="--json --help" ;;
      completion) words="bash zsh fish" ;;
      help) words="` + commandWords + `" ;;
    esac
  fi
  COMPREPLY=($(compgen -W "$words" -- "$cur"))
}
complete -o default -F _whynot whynot`,
	"zsh": `#compdef whynot
_whynot() {
  local -a words_
  # After -- comes a command, with options of its own.
  if (( ${words[(i)--]} < CURRENT )); then
    _files
    return
  fi
  if (( CURRENT == 2 )); then
    words_=(` + commandWords + `)
  else
    case $words[2] in
      cron|ci|ssh|sudo|systemd) words_=(` + runWords + ` -c --help) ;;
      explain) words_=(` + runWords + ` --help) ;;
      record) words_=(-o -c --help) ;;
      env) words_=(-o --help) ;;
      clean) words_=(--older-than --help) ;;
      summary) words_=(--setup --exit --clue-file --help) ;;
      show) words_=(--help) ;;
      diff|list) words_=(--json --help) ;;
      completion) words_=(bash zsh fish) ;;
      help) words_=(` + commandWords + `) ;;
    esac
  fi
  compadd -- $words_
  _files
}
# Homebrew loads this file on the first Tab; "source" runs it at startup.
if [[ $funcstack[1] = _whynot ]]; then
  _whynot "$@"
else
  compdef _whynot whynot
fi`,
	"fish": `complete -c whynot -n __fish_use_subcommand -f -a "` + commandWords + `"
complete -c whynot -n "__fish_seen_subcommand_from cron ci ssh sudo systemd explain" -l yes -d "Do not ask first"
complete -c whynot -n "__fish_seen_subcommand_from cron ci ssh sudo systemd explain" -l list -d "Only list differences"
complete -c whynot -n "__fish_seen_subcommand_from cron ci ssh sudo systemd explain diff list" -l json -d "Print JSON"
complete -c whynot -n "__fish_seen_subcommand_from cron ci ssh sudo systemd explain" -l input -x -d "Answer to type"
complete -c whynot -n "__fish_seen_subcommand_from cron ci ssh sudo systemd explain" -l timeout -x -d "Limit for each run"
complete -c whynot -n "__fish_seen_subcommand_from cron ci ssh sudo systemd explain" -l max-runs -x -d "Most runs to try"
complete -c whynot -n "__fish_seen_subcommand_from cron ci ssh sudo systemd record" -s c -x -d "Shell code to run"
complete -c whynot -n "__fish_seen_subcommand_from record env" -s o -r -d "File to save to"
complete -c whynot -n "__fish_seen_subcommand_from clean" -l older-than -x -d "Only older recordings"
complete -c whynot -n "__fish_seen_subcommand_from summary" -l setup -r -d "Setup saved where it works"
complete -c whynot -n "__fish_seen_subcommand_from summary" -l exit -x -d "Exit code to report"
complete -c whynot -n "__fish_seen_subcommand_from summary" -l clue-file -r -d "File to save the clue to"
complete -c whynot -n "__fish_seen_subcommand_from help" -f -a "` + commandWords + `"
complete -c whynot -n "__fish_seen_subcommand_from completion" -f -a "bash zsh fish"`,
}

func cmdCompletion(args []string) int {
	if len(args) != 1 || completions[args[0]] == "" {
		return fail("name your shell: whynot completion bash|zsh|fish")
	}
	fmt.Println(completions[args[0]])
	return 0
}
