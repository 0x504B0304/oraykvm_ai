param([switch]$ArmOnly)
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
$a2old = @($env:GOOS,$env:GOARCH,$env:GOARM,$env:CGO_ENABLED)
try {
    $env:CGO_ENABLED='0'
    $env:GOOS='windows'
    $env:GOARCH='amd64'
    go test ./...
    if ($LASTEXITCODE) { throw 'Tests failed' }
    if (!$ArmOnly) {
        go build -trimpath -ldflags '-s -w' -o a2d.exe .
        if ($LASTEXITCODE) { throw 'Windows build failed; close the running a2d.exe first or use -ArmOnly' }
    }
    $env:GOOS='linux'
    $env:GOARCH='arm'
    $env:GOARM='7'
    foreach ($a2bin in @('a2d','status','probe','replay','reviewstub')) {
        $a2pkg = if ($a2bin -eq 'a2d') { '.' } else { "./cmd/$a2bin" }
        go build -trimpath -ldflags '-s -w' -o "$a2bin-arm" $a2pkg
        if ($LASTEXITCODE) { throw "ARM build failed: $a2bin" }
    }
    go test -c -o status-arm.test ./cmd/status
    if ($LASTEXITCODE) { throw 'ARM supervisor test build failed' }
} finally {
    $env:GOOS,$env:GOARCH,$env:GOARM,$env:CGO_ENABLED = $a2old
    Pop-Location
}
