#!/bin/sh
# Check the CLI renderer against the newest stable v8 tag available locally.
set -eu

latest=$(git tag --list 'v8.*' --sort=-version:refname | awk '/^v8\.[0-9]+\.[0-9]+$/ { print; exit }')
if [ -z "$latest" ]; then
    echo "No stable v8 tags available locally, skipping the CLI version check." >&2
    exit 0
fi

renderer=$(GOPROXY=off go -C cmd/pongo2 list -mod=readonly -m -f '{{.Version}}' github.com/flosch/pongo2/v8)
if [ "$renderer" != "$latest" ]; then
    echo "The CLI uses pongo2 $renderer. Update cmd/pongo2/go.mod and go.sum to $latest." >&2
    exit 1
fi
