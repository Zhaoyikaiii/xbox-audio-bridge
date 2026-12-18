set windows-shell := ["powershell.exe", "-NoProfile", "-Command"]

name := "xboxpipe"
target_arch := `go env GOARCH`
archive := name + "-" + os() + "-" + target_arch
version := env("RELEASE_VERSION", "dev")
export CGO_ENABLED := if os() == "macos" { "1" } else { "0" }

default:
    @just --list

check:
    go vet ./...
    go test -count=1 ./...

[windows]
build:
    go run ./tools/icon windows
    go build -trimpath -ldflags "-s -w -X main.version={{version}}" -o dist/bin/{{name}}.exe ./cmd/{{name}}
    go build -trimpath -ldflags "-s -w -H=windowsgui" -o dist/bin/{{name}}-tray.exe ./cmd/{{name}}-tray

[macos]
build:
    MACOSX_DEPLOYMENT_TARGET=13.0 go build -trimpath -ldflags "-s -w -X main.version={{version}} -linkmode=external -extldflags=-Wl,-sectcreate,__TEXT,__info_plist,cmd/{{name}}/Info.plist" -o dist/bin/{{name}} ./cmd/{{name}}
    codesign --force --sign - dist/bin/{{name}}

[windows]
package: build
    Compress-Archive -LiteralPath dist/bin/{{name}}.exe,dist/bin/{{name}}-tray.exe -DestinationPath dist/{{archive}}.zip -Force

[macos]
package: build
    tar -czf dist/{{archive}}.tar.gz -C dist/bin {{name}}
