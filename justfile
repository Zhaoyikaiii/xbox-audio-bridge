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
    go run ./tools/icon macos
    mkdir -p dist/bin/{{name}}.app/Contents/MacOS dist/bin/{{name}}.app/Contents/Resources
    iconutil -c icns dist/xboxpipe.iconset -o dist/bin/{{name}}.app/Contents/Resources/xboxpipe.icns
    cp cmd/{{name}}-tray/Info.plist dist/bin/{{name}}.app/Contents/Info.plist
    version='{{version}}'; if [ "$version" != dev ]; then for field in CFBundleVersion CFBundleShortVersionString; do plutil -replace "$field" -string "${version#v}" dist/bin/{{name}}.app/Contents/Info.plist; done; fi
    MACOSX_DEPLOYMENT_TARGET=13.0 go build -trimpath -ldflags "-s -w" -o dist/bin/{{name}}.app/Contents/MacOS/{{name}}-tray ./cmd/{{name}}-tray
    codesign --force --sign - dist/bin/{{name}}.app

[windows]
package: build
    Compress-Archive -LiteralPath dist/bin/{{name}}.exe,dist/bin/{{name}}-tray.exe -DestinationPath dist/{{archive}}.zip -Force

[macos]
package: build
    COPYFILE_DISABLE=1 tar -czf dist/{{archive}}.tar.gz -C dist/bin {{name}} {{name}}.app
