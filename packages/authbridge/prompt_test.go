package authbridge

import (
	"reflect"
	"testing"
)

func TestClassifyOpenURL(t *testing.T) {
	cases := []struct {
		name string
		in   ompOpenURL
		want flowKind
	}{
		{
			name: "loopback localhost",
			in:   ompOpenURL{URL: "https://claude.ai/oauth/authorize?client_id=x&redirect_uri=http%3A%2F%2Flocalhost%3A54545%2Fcallback&state=ST"},
			want: oauthLoopbackKind{authURL: "https://claude.ai/oauth/authorize?client_id=x&redirect_uri=http%3A%2F%2Flocalhost%3A54545%2Fcallback&state=ST", state: "ST", port: "54545", path: "/callback"},
		},
		{
			name: "loopback 127.0.0.1 with nested path",
			in:   ompOpenURL{URL: "https://auth.example.com/a?redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fauth%2Fcallback&state=Q"},
			want: oauthLoopbackKind{authURL: "https://auth.example.com/a?redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fauth%2Fcallback&state=Q", state: "Q", port: "1455", path: "/auth/callback"},
		},
		{
			name: "loopback ipv6",
			in:   ompOpenURL{URL: "https://auth.example.com/a?redirect_uri=http%3A%2F%2F%5B%3A%3A1%5D%3A8080%2Fcb&state=Z"},
			want: oauthLoopbackKind{authURL: "https://auth.example.com/a?redirect_uri=http%3A%2F%2F%5B%3A%3A1%5D%3A8080%2Fcb&state=Z", state: "Z", port: "8080", path: "/cb"},
		},
		{
			name: "loopback without state",
			in:   ompOpenURL{URL: "https://openrouter.ai/auth?redirect_uri=http%3A%2F%2Flocalhost%3A54549%2Fcallback"},
			want: oauthLoopbackKind{authURL: "https://openrouter.ai/auth?redirect_uri=http%3A%2F%2Flocalhost%3A54549%2Fcallback", port: "54549", path: "/callback"},
		},
		{
			name: "https redirect is not loopback",
			in:   ompOpenURL{URL: "https://accounts.example.com/auth?redirect_uri=https%3A%2F%2Flocalhost%3A54545%2Fcallback&state=S"},
			want: deviceCodeKind{verificationURI: "https://accounts.example.com/auth?redirect_uri=https%3A%2F%2Flocalhost%3A54545%2Fcallback&state=S"},
		},
		{
			name: "remote http redirect is not loopback",
			in:   ompOpenURL{URL: "https://accounts.example.com/auth?redirect_uri=http%3A%2F%2Fevil.example%3A54545%2Fcallback&state=S"},
			want: deviceCodeKind{verificationURI: "https://accounts.example.com/auth?redirect_uri=http%3A%2F%2Fevil.example%3A54545%2Fcallback&state=S"},
		},
		{
			name: "lookalike loopback host",
			in:   ompOpenURL{URL: "https://accounts.example.com/auth?redirect_uri=http%3A%2F%2Flocalhost.evil.example%3A54545%2Fcallback&state=S"},
			want: deviceCodeKind{verificationURI: "https://accounts.example.com/auth?redirect_uri=http%3A%2F%2Flocalhost.evil.example%3A54545%2Fcallback&state=S"},
		},
		{
			name: "userinfo loopback is refused",
			in:   ompOpenURL{URL: "https://accounts.example.com/auth?redirect_uri=http%3A%2F%2Fuser%40127.0.0.1%3A54545%2Fcallback&state=S"},
			want: deviceCodeKind{verificationURI: "https://accounts.example.com/auth?redirect_uri=http%3A%2F%2Fuser%40127.0.0.1%3A54545%2Fcallback&state=S"},
		},
		{
			name: "device code",
			in:   ompOpenURL{URL: "https://www.kimi.com/code/authorize_device?user_code=AB-12", Instructions: "Enter code: AB-12"},
			want: deviceCodeKind{verificationURI: "https://www.kimi.com/code/authorize_device?user_code=AB-12", userCode: "AB-12", instructions: "Enter code: AB-12"},
		},
		{
			name: "no redirect_uri and no code",
			in:   ompOpenURL{URL: "https://cursor.com/loginDeepControl?challenge=C", Instructions: ""},
			want: deviceCodeKind{verificationURI: "https://cursor.com/loginDeepControl?challenge=C"},
		},
		{
			name: "non web scheme drops the url",
			in:   ompOpenURL{URL: "javascript:alert(1)", Instructions: "Enter code: AB-12"},
			want: deviceCodeKind{userCode: "AB-12", instructions: "Enter code: AB-12"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyOmpPrompt(nil, tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("classify = %#v\nwant       %#v", got, tc.want)
			}
		})
	}
}

func TestClassifyInput(t *testing.T) {
	loop := oauthLoopbackKind{authURL: "https://a/?state=S", state: "S", port: "1", path: "/"}
	device := deviceCodeKind{verificationURI: "https://d/", userCode: "AB-12"}
	docs := deviceCodeKind{verificationURI: "https://docs.example.com/keys"}
	manual := manualCodeKind{prompt: "p", authURL: "https://a/?state=T", state: "T"}

	cases := []struct {
		name string
		prev flowKind
		in   ompInput
		want flowKind
	}{
		{"input after a loopback keeps the kind", loop, ompInput{ID: "i", Title: "Paste the authorization code (or full redirect URL):"}, loop},
		{"input after a device code keeps the kind", device, ompInput{ID: "i", Title: "anything"}, device},
		{
			"api key prompt after a docs page",
			docs, ompInput{ID: "i", Title: "Paste your Z.AI API key", Placeholder: "sk-..."},
			manualCodeKind{prompt: "Paste your Z.AI API key", authURL: "https://docs.example.com/keys"},
		},
		{
			"first prompt is an input",
			nil, ompInput{ID: "i", Title: "Paste your API key"},
			manualCodeKind{prompt: "Paste your API key"},
		},
		{
			"risk acknowledgement",
			nil, ompInput{ID: "i", Title: "\u26a0 Antigravity CLI: use at your own risk\n\nType \"yes\" to accept", Placeholder: "yes"},
			riskAckKind{prompt: "\u26a0 Antigravity CLI: use at your own risk\n\nType \"yes\" to accept"},
		},
		{
			"yes placeholder alone is not a risk prompt",
			nil, ompInput{ID: "i", Title: "Continue?", Placeholder: "yes"},
			manualCodeKind{prompt: "Continue?"},
		},
		{
			"risk title without the yes placeholder is not a risk prompt",
			nil, ompInput{ID: "i", Title: "use at your own risk", Placeholder: "type here"},
			manualCodeKind{prompt: "use at your own risk"},
		},
		{
			"input after a manual code keeps the url and state",
			manual, ompInput{ID: "i", Title: "Paste the code again"},
			manualCodeKind{prompt: "Paste the code again", authURL: "https://a/?state=T", state: "T"},
		},
		{
			"after a risk acknowledgement",
			riskAckKind{prompt: "x"}, ompInput{ID: "i", Title: "Paste your key"},
			manualCodeKind{prompt: "Paste your key"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyOmpPrompt(tc.prev, tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("classify = %#v\nwant       %#v", got, tc.want)
			}
		})
	}
}

func TestOpenURLAfterRiskAckBecomesTheKind(t *testing.T) {
	var kind flowKind = riskAckKind{prompt: "x"}
	kind = classifyOmpPrompt(kind, ompOpenURL{URL: "https://d.example.com/device", Instructions: "Enter code: QQ-11"})
	want := deviceCodeKind{verificationURI: "https://d.example.com/device", userCode: "QQ-11", instructions: "Enter code: QQ-11"}
	if !reflect.DeepEqual(kind, want) {
		t.Fatalf("kind = %#v, want %#v", kind, want)
	}
}

func TestCapPromptStripsControlCharactersAndBoundsLength(t *testing.T) {
	if got := capPrompt("a\x00b\x1b[31mc\x7f", 100); got != "a b [31mc" {
		t.Fatalf("capPrompt = %q", got)
	}
	if got := capPrompt("line1\nline2\ttab", 100); got != "line1\nline2\ttab" {
		t.Fatalf("capPrompt must keep layout, got %q", got)
	}
	long := make([]rune, 5000)
	for i := range long {
		long[i] = '\u00e9'
	}
	if got := []rune(capPrompt(string(long), 2048)); len(got) != 2048 {
		t.Fatalf("capPrompt length = %d", len(got))
	}
	if got := capMessage("a\nb", 10); got != "a b" {
		t.Fatalf("capMessage = %q", got)
	}
}
