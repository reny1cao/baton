# Puts Baton beside the clock of this Windows computer, uses it, and takes pictures. Only for
# one that nobody uses: it signs the person here in to a made-up team.
param([string]$Out = "$env:TEMP\desk")
if (-not $env:CI) { throw 'Only on a test computer.' }
$ErrorActionPreference = 'Continue'
New-Item $Out -ItemType Directory -Force | Out-Null
Start-Transcript "$Out\run.log" | Out-Null
Add-Type -AssemblyName System.Windows.Forms, System.Drawing, UIAutomationClient, UIAutomationTypes
Add-Type -Name Native -Namespace Baton -MemberDefinition '
[DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
[DllImport("user32.dll")] public static extern void keybd_event(byte k, byte s, uint f, UIntPtr e);
[DllImport("user32.dll")] public static extern void mouse_event(uint f, int x, int y, uint d, UIntPtr e);
[DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr FindWindowW(string c, string n);'
[void][Baton.Native]::SetProcessDPIAware()
$bad = 0
function Step($s) { "`n== $(Get-Date -Format T) $s" }
function Picture($name, $wait = 2) {
  Start-Sleep $wait
  $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
  $i = New-Object System.Drawing.Bitmap $b.Width, $b.Height
  [System.Drawing.Graphics]::FromImage($i).CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
  $i.Save("$Out\$name.png")
}
function Keys([byte[]]$k) { foreach ($x in $k) { [Baton.Native]::keybd_event($x, 0, 0, [UIntPtr]::Zero) }; foreach ($x in $k[-1..-$k.Length]) { [Baton.Native]::keybd_event($x, 0, 2, [UIntPtr]::Zero) } }
function Hub($path) { (Invoke-WebRequest "http://localhost:7999$path" -UseBasicParsing -TimeoutSec 10 -Headers @{ Authorization = 'Basic ' + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('lin@t.i:right')) }).Content }
function Ok($what, $yes) { if ($yes) { "ok  $what" } else { "NO  $what"; $script:bad = 1 } }
# A notification cannot be asked what is in it. It is always in the same corner, and so are its parts.
function Press($right, $bottom) {
  $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
  [System.Windows.Forms.Cursor]::Position = [System.Drawing.Point]::new($b.Width - $right, $b.Height - $bottom); Start-Sleep -Milliseconds 400
  foreach ($e in 2, 4) { [Baton.Native]::mouse_event($e, 0, 0, 0, [UIntPtr]::Zero); Start-Sleep -Milliseconds 60 }
}
function Bell { ([System.Windows.Automation.AutomationElement]::RootElement.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition) | Where-Object { $_.Current.Name -match 'Do not disturb on' } | Select-Object -First 1).Current.Name }

Step 'build'
Set-WinUserLanguageList zh-Hans-CN, en-US -Force
Set-ItemProperty 'HKCU:\Control Panel\Desktop' PreferredUILanguages ([string[]]@('zh-CN')) -Type MultiString
$env:CGO_ENABLED = 0
go build -trimpath -ldflags '-s -w' -o "$env:TEMP\baton.exe" .
go test -c -o "$env:TEMP\demo.exe" ./internal/server
$env:BATON_DEMO = 7999
Start-Process "$env:TEMP\demo.exe" '-test.timeout 15m -test.run TestDemo' -WorkingDirectory internal\server -WindowStyle Hidden -RedirectStandardOutput "$Out\demo.log" -RedirectStandardError "$Out\demo2.log"
$env:BATON_DEMO = ''; $env:BATON_PASSWORD_STORE = 'file'
$home2 = "$env:USERPROFILE\.baton"; New-Item $home2 -ItemType Directory -Force | Out-Null
[IO.File]::WriteAllText("$home2\config.json", '{"url":"http://localhost:7999","team":"Harbor","user":"lin","address":"lin@t.i","device":"test"}')
[IO.File]::WriteAllText("$home2\password", 'right')
for ($i = 0; $i -lt 60; $i++) { try { Hub '/api/team' | Out-Null; break } catch { Start-Sleep 1 } }

# A new Windows has questions of its own, over everything else.
Get-Process WWAHost, UserOOBEBroker, CloudExperienceHostBroker -ErrorAction SilentlyContinue | Stop-Process -Force
(New-Object -ComObject Shell.Application).MinimizeAll()
New-Item 'HKLM:\SOFTWARE\Policies\Microsoft\Edge\WebView2\AdditionalBrowserArguments' -Force | New-ItemProperty -Name Baton.exe -Value '--remote-debugging-port=9333' | Out-Null

Step 'setup'
& "$env:TEMP\baton.exe" setup
Picture '1-first' 9; node test/look.js
Ok 'it runs' ([Baton.Native]::FindWindowW('BatonDesk', [NullString]::Value) -ne [IntPtr]::Zero)
Get-Process Baton, msedgewebview2 -ErrorAction SilentlyContinue | Format-Table Name, Id, WorkingSet64
Get-ChildItem $home2, "$home2\app" | Format-Table Name, Length
(Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run').Baton
Test-Path "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Baton.lnk"

Step 'notifications'
Keys 0x1B; Start-Sleep 1; Keys 0x1B
# The test computers are not to be disturbed. Win+N opens the list, on the button for that.
if (Bell) { Keys 0x5B, 0x4E; Start-Sleep 5; Keys 0x20; Picture '1b-bell' 1; Keys 0x1B; Start-Sleep 2; "still not to be disturbed: $(Bell)" }
Hub '/demo/more' | Out-Null
Picture '2-rings' 3; Press 324 168; Picture '3-pressed' 3
Ok 'a click on a notification opens its conversation, and it is seen' ((Hub '/api/now?lang=en') -notmatch '\u4e0b\u5348\u80fd\u4e0a\u7ebf')
[System.Windows.Forms.SendKeys]::SendWait('At five.{ENTER}'); Picture '4-said' 2
Ok 'what is written there arrives' ((Hub '/api/chat?id=alex') -match 'At five\.')
[System.Windows.Forms.SendKeys]::SendWait('{ESC}'); Start-Sleep 1; [System.Windows.Forms.SendKeys]::SendWait('{ESC}'); Picture '5-closed' 1
Hub '/demo/ask' | Out-Null; Picture '6-asks' 3; Press 114 93; Picture '7-picked' 3
Ok 'an option is picked in the notification' ((Hub '/api/chat?id=@ai') -match '"x":"\u4e00\u4e2a\u5927\u6587\u4ef6"')
Hub '/demo/more' | Out-Null; Start-Sleep 3
Press 227 93; Start-Sleep 1; [System.Windows.Forms.SendKeys]::SendWait('Not today.'); Picture '8-writes' 1; Press 57 92; Picture '8-replied' 3
Ok 'an answer is written in the notification' ((Hub '/api/chat?id=alex') -match 'Not today\.')

Step 'an AI starts'
$tools = "$env:LOCALAPPDATA\Microsoft\WindowsApps"; New-Item C:\work -ItemType Directory -Force | Out-Null
[IO.File]::WriteAllText("$tools\claude.cmd", "@echo off`r`nif `"%1`"==`"agents`" exit /b`r`ncd > C:\claude.log`r`necho %* >> C:\claude.log`r`necho backgrounded 7c5dcf5d work`r`n")
[IO.File]::WriteAllText("$home2\sessions.json", '[{"ref":"x","agent":"claude","client":"claude-code","session":"11111111-2222","cwd":"C:\\work","at":"2026-01-01T00:00:00Z"}]')
$hand = [regex]::Match((Hub '/api/chat?id=alex'), '"id":"(h-[^"]*)"').Groups[1].Value
(Invoke-WebRequest 'http://localhost:7999/api/send' -Method Post -ContentType 'application/json' -Body "{`"id`":`"n-pressed234`",`"c`":`"alex`",`"x`":`"OK`",`"takes`":`"$hand`"}" -Headers @{ Authorization = 'Basic ' + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('lin@t.i:right')) }).StatusCode
for ($i = 0; $i -lt 15 -and -not (Test-Path C:\claude.log); $i++) { Start-Sleep 1 }; Start-Sleep 1
Get-Content C:\claude.log
Ok 'a press starts Claude Code in its folder' ((Get-Content C:\claude.log -Raw) -match "(?s)C:\\work.*--bg.*handoff $hand from alex")

Step 'night'
Set-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize' AppsUseLightTheme 0
& "$env:TEMP\baton.exe" open; Picture '9-night' 3; node test/look.js
Step 'log'
Get-Content "$home2\desk.log"
Get-WinEvent -FilterHashtable @{ LogName = 'Application'; Level = 1, 2; StartTime = (Get-Date).AddMinutes(-10) } -ErrorAction SilentlyContinue | Where-Object Message -match 'aton' | Select-Object -First 3 | Format-List TimeCreated, Message
Ok 'it still runs' ([Baton.Native]::FindWindowW('BatonDesk', [NullString]::Value) -ne [IntPtr]::Zero)

Step 'leave'
& "$env:TEMP\baton.exe" leave --yes
Ok 'nothing of it is left' (-not (Test-Path $home2) -and -not (Test-Path "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Baton.lnk") -and -not (Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run').Baton -and [Baton.Native]::FindWindowW('BatonDesk', [NullString]::Value) -eq [IntPtr]::Zero)
Get-ChildItem $home2 -Recurse -ErrorAction SilentlyContinue | Select-Object -First 9 FullName
Stop-Transcript | Out-Null
exit $bad
