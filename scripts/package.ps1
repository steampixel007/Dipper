param(
    [Parameter(Mandatory)][string]$Version,
    [Parameter(Mandatory)][ValidateSet('windows/amd64', 'linux/amd64', 'darwin/amd64', 'darwin/arm64')][string]$Platform
)
$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path $PSScriptRoot -Parent
Push-Location $repoRoot
try {
    $number = '(0|[1-9][0-9]*)'
    $identifier = '(0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)'
    $pattern = "\A$number\.$number\.$number(-$identifier(\.$identifier)*)?(\+[0-9a-zA-Z-]+(\.[0-9a-zA-Z-]+)*)?\z"
    if ($Version -notmatch $pattern) { throw 'Expected a SemVer version without v' }
    $goos, $goarch = $Platform.Split('/')
    if (($goos -eq 'windows' -and !$IsWindows) -or
        ($goos -eq 'linux' -and !$IsLinux) -or
        ($goos -eq 'darwin' -and !$IsMacOS)) { throw 'Package on the target operating system' }
    if ($env:GOOS -or $env:GOARCH) { throw 'Unset GOOS and GOARCH before running the host packaging tool' }

    $configPath = Join-Path $repoRoot 'mygo.json'
    $versionPath = Join-Path $repoRoot 'cmd/dipper/release_version_generated.go'
    $changelogPath = $null
    if (Test-Path -LiteralPath $versionPath) { throw "Remove the leftover generated file before packaging: $versionPath" }
    $original = [IO.File]::ReadAllBytes($configPath)
    $originalCgo = $env:CGO_ENABLED
    try {
        $config = Get-Content $configPath -Raw | ConvertFrom-Json -AsHashtable
        $config.version = $Version
        # Apple's bundle version fields accept numeric components, not SemVer suffixes.
        $core = ($Version -split '[-+]')[0]
        $config.macos.infoPlist.CFBundleVersion = $core
        $config.macos.infoPlist.CFBundleShortVersionString = $core
        $publicKey = ''
        if ($config.ContainsKey('updates') -and $config.updates -is [hashtable] -and $config.updates.ContainsKey('publicKey')) {
            $publicKey = [string]$config.updates.publicKey
        }
        if (-not $publicKey -and $env:MYGO_UPDATER_PUBLIC_KEY) {
            $publicKey = $env:MYGO_UPDATER_PUBLIC_KEY.Trim()
        }
        if ($publicKey) {
            if (-not $config.ContainsKey('updates') -or $config.updates -isnot [hashtable]) {
                $config.updates = @{}
            }
            $config.updates.publicKey = $publicKey
            if (-not $config.updates.ContainsKey('github') -or -not $config.updates.github) {
                $config.updates.github = 'steampixel007/Dipper'
            }
            $notesPath = Join-Path $repoRoot "docs/releases/v$Version.md"
            if (Test-Path -LiteralPath $notesPath) {
                $cacheDir = Join-Path $repoRoot '.cache'
                New-Item -ItemType Directory -Force $cacheDir | Out-Null
                $changelogPath = Join-Path $cacheDir "mygo-changelog-$Version.md"
                $notes = (Get-Content -LiteralPath $notesPath -Raw).Trim()
                [IO.File]::WriteAllText($changelogPath, "## $Version`n`n$notes`n")
                $config.updates.changelog = ".cache/mygo-changelog-$Version.md"
            }
        }
        [IO.File]::WriteAllText($configPath, ($config | ConvertTo-Json -Depth 10))
        # MyGo supplies its own linker flags; keep the full tag independently of Apple's numeric bundle version.
        [IO.File]::WriteAllText($versionPath, "package main`n`nfunc init() { version = `"$Version`" }`n")
        $env:CGO_ENABLED = '0'
        go tool mygo build -platform $Platform -skip-notarize
        if ($LASTEXITCODE) { throw 'MyGo packaging failed' }
    } finally {
        $env:CGO_ENABLED = $originalCgo
        [IO.File]::WriteAllBytes($configPath, $original)
        Remove-Item -LiteralPath $versionPath -ErrorAction SilentlyContinue
        if ($changelogPath) { Remove-Item -LiteralPath $changelogPath -ErrorAction SilentlyContinue }
    }

    $package = Join-Path $repoRoot ".cache/packages/$goos-$goarch"
    $dist = Join-Path $repoRoot 'dist'
    New-Item -ItemType Directory -Force $dist | Out-Null
    $stem = "dipper_${Version}_${goos}_${goarch}"
    switch ($goos) {
        windows {
            Compress-Archive -LiteralPath "$package/Dipper.exe" -DestinationPath "$dist/$stem.zip" -Force
            $installer = @(Get-ChildItem -LiteralPath $package -Filter '*.exe' | Where-Object Name -ne 'Dipper.exe')
            if ($installer.Count -ne 1) { throw 'Expected exactly one Windows installer' }
            Copy-Item -LiteralPath $installer[0].FullName -Destination "$dist/${stem}_setup.exe"
        }
        linux {
            tar -czf "$dist/$stem.tar.gz" -C $package dipper
            if ($LASTEXITCODE) { throw 'Linux archive failed' }
            $deb = @(Get-ChildItem -LiteralPath $package -Filter '*.deb')
            if ($deb.Count -ne 1) { throw 'Expected exactly one Debian package' }
            Copy-Item -LiteralPath $deb[0].FullName -Destination "$dist/$stem.deb"
        }
        darwin {
            tar -czf "$dist/$stem.tar.gz" -C $package Dipper.app
            if ($LASTEXITCODE) { throw 'macOS archive failed' }
            $dmg = @(Get-ChildItem -LiteralPath $package -Filter '*.dmg')
            if ($dmg.Count -ne 1) { throw 'Expected exactly one macOS disk image' }
            Copy-Item -LiteralPath $dmg[0].FullName -Destination "$dist/$stem.dmg"
        }
    }
    $updateArtifacts = @(
        "update-${goos}-${goarch}.json",
        "dipper-${Version}-${goos}-${goarch}.tar.gz"
    )
    foreach ($name in $updateArtifacts) {
        $src = Join-Path $package $name
        if (Test-Path -LiteralPath $src) {
            Copy-Item -LiteralPath $src -Destination (Join-Path $dist $name) -Force
        }
    }
    foreach ($delta in @(Get-ChildItem -LiteralPath $package -Filter "dipper-*-to-${Version}-${goos}-${goarch}.delta" -ErrorAction SilentlyContinue)) {
        Copy-Item -LiteralPath $delta.FullName -Destination (Join-Path $dist $delta.Name) -Force
    }
    Get-ChildItem -LiteralPath $dist | Where-Object { $_.Name -Like "$stem*" -or $_.Name -Like "update-${goos}-${goarch}.json" -or $_.Name -Like "dipper-*${Version}-${goos}-${goarch}.*" } | Select-Object Name, Length
} finally {
    Pop-Location
}
