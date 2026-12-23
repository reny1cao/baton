# Puts Baton in ~\.baton. With $env:BATON_INVITE set, it also joins the team.
# In a block of its own, so nothing here stays behind in your PowerShell.
& {
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue' # the progress bar makes downloads many times slower
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
  $base = '@BASE@'
  $team = '@TEAM@'
  # The computer's own kind, also in a PowerShell that runs in emulation.
  $cpu = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Environment').PROCESSOR_ARCHITECTURE
  $arch = @{ AMD64 = 'amd64'; ARM64 = 'arm64' }[$cpu]
  if (-not $arch) { throw "Baton: there is no version for $cpu." }
  $file = "baton-windows-$arch.exe"

  $dir = if ($env:BATON_HOME) { $env:BATON_HOME } else { Join-Path $env:USERPROFILE '.baton' }
  $dir = Join-Path $dir 'bin'
  [void](New-Item -ItemType Directory -Force $dir)
  $new = Join-Path $dir "new-$PID.exe"
  try {
    "Getting Baton from $team"
    Invoke-WebRequest "$base/$file" -OutFile $new -UseBasicParsing
    $sums = (Invoke-WebRequest "$base/SHA256SUMS" -UseBasicParsing).Content
    if ($sums -is [byte[]]) { $sums = [Text.Encoding]::ASCII.GetString($sums) }
    # Get-FileHash is missing where PowerShell cannot load its script modules.
    $read = [IO.File]::OpenRead($new)
    try { $have = [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($read)) -replace '-' } finally { $read.Dispose() }
    if ($sums -notmatch "(?mi)^$have\s+\*?$([regex]::Escape($file))\s*$") { throw 'Baton: the download is damaged: its checksum is wrong. Nothing was installed.' }
    # It copies itself into place.
    if ($env:BATON_INVITE) { & $new join $team } else { & $new setup }
    if ($LASTEXITCODE) { throw 'Baton was not set up. The reason is above.' }
  } finally {
    Remove-Item $new -Force -ErrorAction SilentlyContinue
  }
}
