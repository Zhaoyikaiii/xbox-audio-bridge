param([switch]$InstallOnly)

$ErrorActionPreference = 'Stop'
$architecture = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
if ($architecture -ne 'AMD64') { throw 'The Windows release supports x64.' }

$base = 'https://github.com/Zhaoyikaiii/xbox-audio-bridge/releases'
$root = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'xbox-audio-bridge'
$bin = Join-Path $root 'bin'
$exe = Join-Path $bin 'xbox-audio-bridge.exe'
if (Test-Path -LiteralPath $exe -PathType Leaf) {
    & $exe update
    if ($LASTEXITCODE -ne 0) { throw "Update failed (exit $LASTEXITCODE)." }
} else {
    [IO.Directory]::CreateDirectory($root) | Out-Null
    $stage = Join-Path $root ([Guid]::NewGuid().ToString('N'))
    $payload = Join-Path $stage 'bin'
    [IO.Directory]::CreateDirectory($payload) | Out-Null
    try {
        $latest = & curl.exe -fsSL --proto '=https' --proto-redir '=https' --max-time 30 -o NUL -w '%{url_effective}' "$base/latest"
        if ($LASTEXITCODE -ne 0 -or $latest -notmatch ('^' + [regex]::Escape($base) + '/tag/(v[0-9]+\.[0-9]+\.[0-9]+)$')) {
            throw 'Could not resolve the latest release tag.'
        }
        $tag = $Matches[1]
        $asset = 'xbox-audio-bridge-windows-amd64.zip'
        $zip = Join-Path $stage $asset
        $manifest = Join-Path $stage 'SHA256SUMS'
        & curl.exe -fsSL --proto '=https' --proto-redir '=https' --max-time 120 -o $manifest "$base/download/$tag/SHA256SUMS"
        if ($LASTEXITCODE -ne 0) { throw "Could not download the checksums for $tag." }
        & curl.exe -fsSL --proto '=https' --proto-redir '=https' --max-time 120 -o $zip "$base/download/$tag/$asset"
        if ($LASTEXITCODE -ne 0) { throw "Could not download $asset." }
        $expected = @(Get-Content -LiteralPath $manifest | ForEach-Object {
            $fields = $_.Trim() -split '\s+'
            if ($fields.Count -eq 2 -and $fields[1].TrimStart('*') -ceq $asset) { $fields[0] }
        })
        if ($expected.Count -ne 1 -or $expected[0] -ne (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash) {
            throw "SHA-256 verification failed for $asset."
        }
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $archive = [IO.Compression.ZipFile]::OpenRead($zip)
        try {
            foreach ($name in @('xbox-audio-bridge.exe', 'xbox-audio-bridge-tray.exe')) {
                $entry = $archive.GetEntry($name)
                if ($null -eq $entry -or $entry.Length -le 0 -or $entry.Length -gt 64MB) { throw "Invalid archive entry: $name." }
                [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, (Join-Path $payload $name))
            }
        } finally {
            $archive.Dispose()
        }
        try {
            [IO.Directory]::Move($payload, $bin)
        } catch [IO.IOException] {
            if (!(Test-Path -LiteralPath $exe -PathType Leaf)) { throw }
        }
        Write-Host "Installed Xbox Audio Bridge in $bin."
    } finally {
        # This is a freshly allocated stage directory under the user's install root.
        if ([IO.Path]::GetDirectoryName([IO.Path]::GetFullPath($stage)) -ne [IO.Path]::GetFullPath($root)) {
            throw 'Unexpected staging directory.'
        }
        Remove-Item -LiteralPath $stage -Recurse -Force
    }
}

if (!$InstallOnly) {
    & $exe start
    if ($LASTEXITCODE -ne 0) { throw "Xbox Audio Bridge exited with code $LASTEXITCODE." }
}
