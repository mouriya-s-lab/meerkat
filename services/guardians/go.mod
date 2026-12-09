module github.com/mouriya-s-lab/meerkat/services/guardians

go 1.27.3

require (
	github.com/cli/go-gh/v2 v2.17.0
	github.com/goccy/go-yaml v1.19.2
	github.com/mouriya-s-lab/meerkat/packages/acprpc v0.0.0
	github.com/mouriya-s-lab/meerkat/packages/agentrpc v0.0.0
	github.com/mouriya-s-lab/meerkat/packages/authbridge v0.0.0
	github.com/mouriya-s-lab/meerkat/packages/omprpc v0.0.0
)

require (
	github.com/aymanbagabas/go-osc52/v2 v2.0.1 // indirect
	github.com/cli/safeexec v1.0.1 // indirect
	github.com/cli/shurcooL-graphql v0.0.4 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/henvic/httpretty v0.2.0 // indirect
	github.com/kr/pretty v0.3.1 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/muesli/termenv v0.16.0 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	github.com/thlib/go-timezone-local v0.0.9 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/term v0.47.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
	modernc.org/sqlite v1.64.0 // indirect
)

replace github.com/mouriya-s-lab/meerkat/packages/agentrpc => ../../packages/agentrpc

replace github.com/mouriya-s-lab/meerkat/packages/omprpc => ../../packages/omprpc

replace github.com/mouriya-s-lab/meerkat/packages/acprpc => ../../packages/acprpc

replace github.com/mouriya-s-lab/meerkat/packages/authbridge => ../../packages/authbridge
