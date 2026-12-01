.PHONY: deps build clean test verify cli package

SHELL := /bin/sh

deps:
	npm install --prefix frontend
	npm install --prefix desktop
	npm install --prefix cli/packages/ink
	npm install --prefix cli

build:
	npm run build:frontend
	npm run build:cli
	go build -o slimebot ./cmd/server

cli:
	npm --prefix cli install
	npm --prefix cli run build
	go build -tags slimebot_cli -o slimebot-cli ./cmd/cli

package:
	./scripts/package-release.sh

clean:
	$(RM) -f slimebot slimebot.exe slimebot-cli slimebot-cli.exe
	@if [ -d web/dist ]; then find web/dist -mindepth 1 -delete; fi
	rm -rf cli/dist
	rm -rf dist

test:
	go test ./...

verify:
	npm run verify
