# Security

Please report security problems privately, through
[GitHub's private form](https://github.com/thecodeworm/whynot/security/advisories/new),
not in a public issue. Only the latest release gets fixes.

Worth reporting: a secret that gets saved or printed, or a way to make whynot
run something without asking.

Known limits:

- Secrets are recognized by pattern, so whynot can miss some.
- The command itself is saved as typed. whynot warns when it looks like it holds
  a secret.
- `whynot explain` runs the command inside a recording. Only use recordings you
  trust, just as you would with a script. Before it asks, whynot names variables
  in a recording file that can run other code, but it cannot know them all.
