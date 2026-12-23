module github.com/flosch/pongo2/cmd/pongo2

go 1.27.0

require (
	// Pinned to the unreleased upstream commit 2e90ced, which limits TOML table
	// nesting to 128: v1.6.0, the latest release, lets a 50 KB file with deeply
	// nested inline tables or long dotted keys allocate gigabytes (quadratic
	// memory and CPU DoS, BurntSushi/toml#496). Switch back to the first release
	// that includes the fix; the TOML nesting tests in main_test.go must still pass.
	github.com/BurntSushi/toml v1.6.1-0.20260415155305-2e90ced6a6c2
	github.com/flosch/pongo2/v8 v8.2.0
	go.yaml.in/yaml/v3 v3.0.6
)

require golang.org/x/text v0.41.0 // indirect
