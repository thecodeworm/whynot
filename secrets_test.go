package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSecretThatIsNotUTF8(t *testing.T) {
	needsUnix(t, "variables that can hold any byte")
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\necho \"login with $API_TOKEN\" >&2\nexit 4\n")
	s := side{env: []string{"API_TOKEN=caf\xe9pw9secret"}}
	b.write("log.txt", "login with caf\xe9pw9secret\n")
	for _, c := range []struct {
		args []string
		code int
	}{{[]string{"env"}, 0}, {[]string{"summary", "log.txt"}, 0}, {[]string{"cron", "--yes", "--", b.dir + "/job.sh"}, 3}} {
		if out, code := b.whynot(s, c.args...); code != c.code || strings.Contains(out, "pw9secret") {
			t.Errorf("%v: exit %d\n%s", c.args, code, out)
		}
	}
	if _, code := b.whynot(s, "record", "-o", "r.json", "--", "./job.sh"); code != 4 {
		t.Errorf("record: exit %d", code)
	}
	if saved, err := os.ReadFile(b.dir + "/r.json"); err != nil || strings.Contains(string(saved), "pw9secret") {
		t.Errorf("%v\n%s", err, saved)
	}
}

// A copy of a secret in another variable has to stay hidden everywhere.
func TestCopiesOfSecretsAreHidden(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\n[ -n \"$CURL_ARGS\" ] || { echo CURL_ARGS missing >&2; exit 1; }\n")
	for _, env := range [][]string{
		{"API_TOKEN=pw5secret", "CURL_ARGS=-H X:pw5secret"},
		{"API_TOKEN=correct horse pwsecret", "CURL_ARGS=-H 'X: correct horse pwsecret'"},
		{"DB=postgres://me:pw5secret@host/x", "CURL_ARGS=-u me:pw5secret"}, // a copy of only the password
		{"JAVA_OPTS=-Xmx1g -DtrustStorePassword=pw5secret", "CURL_ARGS=X pw5secret"},
	} {
		s := side{env: env}
		for _, place := range []string{"cron", "ci", "ssh"} {
			for _, args := range [][]string{{"--yes"}, {"--yes", "--json"}, {"--list"}, {"--list", "--json"}} {
				out, _ := b.whynot(s, append(append([]string{place}, args...), "--", b.dir+"/job.sh")...)
				if strings.Contains(out, "secret") && !strings.Contains(out, "secrets.CURL_ARGS") || strings.Contains(out, "pw5") || !strings.Contains(out, "CURL_ARGS") {
					t.Errorf("%s %v with %q\n%s", place, args, env, out)
				}
			}
		}
		b.write("log.txt", "CURL_ARGS missing\n")
		b.whynot(side{env: []string{"CURL_ARGS=x"}}, "env", "-o", "works.json")
		if out, _ := b.whynot(s, "summary", "--setup", "works.json", "log.txt"); strings.Contains(out, "secret") || !strings.Contains(out, "named in the output") {
			t.Errorf("summary with %q\n%s", env, out)
		}
	}
}

func TestSecretsInsideValues(t *testing.T) {
	for value, want := range map[string]bool{
		"host=x password=abc dbname=y":            true,
		"Server=x;Uid=me;Pwd=abc;":                true,
		"-Xmx1g -DtrustStorePassword=changeit":    true,
		"Authorization: Basic dXNlcjpwYXNz":       true,
		"-H 'Authorization: ApiKey abc'":          true,
		"Basic dXNlcjpwYXNz":                      true,
		"-H x-api-key:abc123":                     true,
		`{"user":"me","password":"a b"}`:          true,
		"--host x --password hunter --port 3":     true,
		"root:hunter2@tcp(127.0.0.1:3306)/db":     true,
		"https://x.example/hook?sig=abc123":       true,
		"Cookie: sid=1":                           true,
		"production":                              false,
		"/srv/secret:/run/secret":                 false,
		"-v /srv/token:/run/token":                false,
		"/run/password:hunter2":                   true,
		"/run/password:/hunter2":                  true,
		"password=":                               false,
		"token=true":                              false,
		"basic authentication":                    false,
		"/usr/bin:/bin":                           false,
		"pwd=/home/me":                            false,
		"API_TOKEN is not set":                    false,
		"--token-file /run/token --verbose":       false,
		"https://x.example/?page=2&sort=name":     false,
		"di=34:ln=35:*.tar=31":                    false,
		"--ignore-missing-passwords --log=stdout": false,
	} {
		if got := isSecret("X", value); got != want {
			t.Errorf("%q: got %v", value, got)
		}
	}
}

func TestHideSecrets(t *testing.T) {
	const h = "[hidden]"
	env := map[string]string{"DB": "postgres://me:pa55word@host/x", "API_TOKEN": "hunter2hunter2"}
	for l, want := range map[string]string{
		"password=hunter2x file not found":                        "password=" + h,
		"login failed, password=hunter2x: not found":              "login failed, password=" + h,
		"password: correct horse battery staple":                  "password: " + h,
		"password=correct horse battery staple":                   "password=" + h,
		`password="correct horse" next`:                           "password=" + h + " next",
		`password="correct \" horse" next`:                        "password=" + h + " next",
		`password="correct horse`:                                 "password=" + h,
		"password='ab'cd":                                         "password=" + h,
		"host=x password=a b port=1: timed out":                   "host=x password=" + h + " port=1: timed out",
		`{"password": "a b", "user": "x"}`:                        `{"password": ` + h + `, "user": "x"}`,
		`{\"password\": \"a b\", \"user\": 1}`:                    `{\"password\": ` + h + `, \"user\": 1}`,
		"DB_PASS=abc":                                             "DB_PASS=" + h,
		"Authorization: ApiKey abc":                               "Authorization: " + h,
		"> authorization: Basic YTpi\r":                           "> authorization: " + h + "\r",
		"curl -H 'Authorization: ApiKey abc' https://x failed":    "curl -H 'Authorization: " + h + "' https://x failed",
		"Proxy-Authorization: Digest username=\"a\", nonce=\"b\"": "Proxy-Authorization: " + h,
		"x-api-key: abc":                                          "x-api-key: " + h,
		"tool --api-key=abc --verbose":                            "tool --api-key=" + h + " --verbose",
		"tool --api-key abc123 --verbose":                         "tool --api-key " + h + " --verbose",
		"Cookie: sid=abc; theme=dark":                             "Cookie: " + h,
		"Set-Cookie: sid=abc; Path=/; HttpOnly":                   "Set-Cookie: " + h,
		"GET https://x/?token=abc: 404 for me":                    "GET https://x/?token=" + h + " 404 for me",
		"\x1b[31mpass\x1b[0mword=swordfish":                       "password=" + h,
		"using hunter2\x1b[1mhunter2\x1b(B\x1b[m now":             "using " + h + " now",
		"password=abc123 \fxyz":                                   "password=" + h, // this once took forever
		"cannot log in with pa55word":                             "cannot log in with " + h,
		"token: line three was abc":                               "token: " + h,

		// A quoted name after a name.
		"bad token: 'token': 'hunter2xyz'":              "bad token: " + h,
		"curl -H 'cookie: 'token': 'hunter2xyz'":        "curl -H 'cookie: " + h + "': " + h,
		"bad token: 'x-auth': 'hunter2xyz'":             "bad token: " + h,
		"token='token': 'hunter2xyz'":                   "token=" + h,
		`{"error":"bad token: \"token\": \"hunter2\""}`: `{"error":"bad token: ` + h + `"}`,
		`password: "abc": not found`:                    "password: " + h + ": not found",
		`{"token": 12345, "msg": "all good"}`:           `{"token": ` + h + `, "msg": "all good"}`,

		// Nearly an error message, but not all of it is one.
		"token: hunter2: command not found":                      "token: " + h,
		"password: hunter: not found":                            "password: " + h,
		"get-secret: hunter2: command not found":                 "get-secret: " + h,
		"db-password: qwerty: permission denied":                 "db-password: " + h,
		"db-password: wrong value: qwerty":                       "db-password: " + h,
		"x-auth-token: qwerty: command not found":                "x-auth-token: " + h,
		"password: qwerty open: permission denied":               "password: " + h,
		"password: 123 is invalid":                               "password: " + h,
		"password: 1234: hunter2":                                "password: " + h,
		"token: exec: hunter2":                                   "token: " + h,
		`token: exec: "x" hunter2: not found`:                    "token: " + h,
		"password: open sesame":                                  "password: " + h,
		"secret: open '/x/y' hunter2: permission denied":         "secret: " + h,
		"secret: /hunter2: permission denied":                    "secret: " + h,
		`fetch token: Get "https://x.example/?key=abc12": EOF`:   `fetch token: Get "https://x.example/?key=` + h + `": EOF`,
		`fetch token: Get "https://x.example/?token=abc12": EOF`: `fetch token: Get "https://x.example/?token=` + h + `": EOF`,
		`{"token": null, "password": "hunter2"}`:                 `{"token": null, "password": ` + h + `}`,
		"/run/password:hunter2":                                  "/run/password:" + h,
		"/run/password:/hunter2":                                 "/run/password:" + h,
		"tool --token 'abc', x":                                  "tool --token " + h + ", x",

		// Errors after such a name, as Go and shells write them.
		`fetch token: exec: "gcloud": executable file not found in $PATH`:                                         "",
		`level=error msg="fetch token: exec: \"gcloud\": executable file not found in $PATH"`:                     "",
		"load private key: open /etc/ssl/app/key.pem: permission denied":                                          "",
		"load private key: /etc/ssl/app/key.pem: Permission denied":                                               "",
		"read secret: failed to open file './conf/app.key': No such file or directory":                            "",
		`fetch token: Get "https://auth.example.com/token": dial tcp: lookup auth.example.com: no such host`:      "",
		`fetch token: Post "https://x.example/token?scope=a": dial tcp 10.0.0.1:443: connect: connection refused`: "",
		`get token: Get "https://x.example/t": dial tcp: lookup x.example on 127.0.0.11:53: server misbehaving`:   "",
		`get token: Get "https://x.example/t": context deadline exceeded`:                                         "",
		"get-secret: jq: command not found":                                                                       "",
		"./reset-password: python3: command not found":                                                            "",
		"get-token:3: command not found: jq":                                                                      "",
		"get-token: 3: API_URL: parameter not set":                                                                "",
		`get-token: 3: Syntax error: "(" unexpected`:                                                              "",
		`{"token": null, "msg":"faketool: command not found"}`:                                                    "",
		"{'token': None, 'msg': 'faketool: command not found'}":                                                   "",
		"PATH=/opt/1Password:/usr/bin faketool: not found":                                                        "",

		// Errors about something with such a name. The answer needs these.
		"get-token: command not found":                                  "",
		"sh: 1: get-token: not found":                                   "",
		"./get-token: line 3: faketool: command not found":              "",
		"./get-token: 3: faketool: not found":                           "",
		"job.sh: line 2: API_TOKEN: unbound variable":                   "",
		"job.sh: 2: API_TOKEN: parameter not set":                       "",
		"job.sh: line 2: API_TOKEN: must be set":                        "",
		"cat: /run/api_key: No such file or directory":                  "",
		"cat: '/run/my secret': Permission denied":                      "",
		"open('token'): [Errno 13] Permission denied: '/x/token'":       "",
		"./token: /bin/bash^M: bad interpreter: No such file":           "",
		"get-token: illegal option -- x":                                "",
		"get-token: unrecognized option '--all'":                        "",
		`exec: "get-token": executable file not found in $PATH`:         "",
		"error: option --token requires an argument":                    "",
		"Access denied for user 'me'@'localhost' (using password: YES)": "",
		"[sudo] password for me: ":                                      "",
		"sudo: a password is required":                                  "",
		"error[E0433]: cannot find token::Foo here":                     "",
		"bash: syntax error near unexpected token `('":                  "",
		"pwd: error retrieving current directory":                       "",
	} {
		if want == "" {
			want = l
		}
		got := hideSecrets(l, env)
		if got != want {
			t.Errorf("%q:\n got %q\nwant %q", l, got, want)
		}
		if again := hideSecrets(got, env); again != got {
			t.Errorf("%q changes again to %q", got, again)
		}
	}
}

func TestTypedAnswersAreHidden(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	b.write("job.sh", "#!/bin/sh\nprintf 'Your name? '\nread -r a\necho \"hello $a\"\nexit 1\n")
	for _, extra := range []string{"--yes", "--json"} {
		out, code := b.whynot(side{tty: true}, "ssh", "--yes", extra, "--input", "swordfish", "--", b.dir+"/job.sh")
		if code != 3 || strings.Contains(out, "swordfish") || !strings.Contains(out, "hello [hidden]") {
			t.Errorf("%s: exit %d\n%s", extra, code, out)
		}
	}
}

func TestJSONHasNoUnseenCharacters(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	odd := "a\u009b31m\u007f\u202eb\u200b\U000e0041é😀"
	q, _ := json.Marshal(odd)
	for name, env := range map[string]string{"g.json": `"X":` + string(q), "b.json": `"X":"1"`} {
		b.write(name, `{"version":1,"context":{"argv":["true"],"cwd":"/","env":{`+env+`}},"exit_code":`+map[string]string{"g.json": "0", "b.json": "1"}[name]+`}`)
	}
	out, code := b.whynot(side{}, "explain", "--list", "--json", "g.json", "b.json")
	if code != 0 || strings.ContainsAny(out, "\u009b\u007f\u202e\u200b\U000e0041") || !strings.Contains(out, `\u009b31m\u007f\u202eb\u200b\udb40\udc41é😀`) {
		t.Errorf("exit %d\n%q", code, out)
	}
	var d jsonDifferences
	if err := json.Unmarshal([]byte(out), &d); err != nil || len(d.Differences) != 1 || *d.Differences[0].Works != odd {
		t.Errorf("%v\n%s", err, out)
	}
}

// A folder can have a name like the ones that come before a secret.
func TestFoldersAreNotSecrets(t *testing.T) {
	t.Parallel()
	for _, kv := range []string{
		"PATH=/opt/1Password:/usr/bin:/bin", "PATH=/opt/token:rel/bin:/usr/bin:/bin", "PYTHONPATH=/srv/secret:lib", "CLASSPATH=/srv/token:app.jar",
		"XDG_DATA_DIRS=/opt/cookies:/usr/share", "MANPATH=/opt/My Password:/usr/share/man", "GOPATH=/x/api-key:/y",
	} {
		b := newBox(t)
		if _, code := b.whynot(side{env: []string{kv}}, "env", "-o", "r.json"); code != 0 {
			t.Fatal(code)
		}
		s, err := loadFile(b.dir + "/r.json")
		k, v, _ := strings.Cut(kv, "=")
		if err != nil || s.Context.Env[k] != v {
			t.Errorf("%s: saved as %q, hidden %v, %v", kv, s.Context.Env[k], s.Redacted, err)
		}
	}
	for _, kv := range []string{"HOOK_PATH=/hook?token=hunter2", "DB_PATH=/x/password:hunter2", "APP_PATH=password: a/b", "X_DIRS=//me:pw@x:/y password=a"} {
		if k, v, _ := strings.Cut(kv, "="); !isSecret(k, v) {
			t.Errorf("%s is not hidden", kv)
		}
	}
}

// Output can be anything, also one very long line full of these.
func TestHidingIsFast(t *testing.T) {
	for _, part := range []string{"password: ", "password=a ", "token: open /a/b: ", "get-token: a: ", `\"password\": `, `password="a`, "secret=a \f", "--token x ", "'token: "} {
		start := time.Now()
		hideSecrets(strings.Repeat(part, outputBytes/len(part)), map[string]string{"API_TOKEN": "aaaa"})
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%q: took %s", part, took)
		}
	}
}

func TestWorkflowCommandSecrets(t *testing.T) {
	for _, line := range []string{
		"::set-output name=token::q7xk29vbn4mz",
		"  ::save-state name=api_token::q7xk29vbn4mz",
	} {
		if got := hideSecrets(line, nil); strings.Contains(got, "q7xk29") {
			t.Errorf("hideSecrets(%q) = %q", line, got)
		}
	}
}
