//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"
)

type BridgeStatus struct {
	Running     bool     `json:"running"`
	ProcessID   int      `json:"processId"`
	OpenWindows []string `json:"openWindows"`
	Error       string   `json:"error"`
}

func runHiddenPowerShell(script string, envVars ...string) (string, error) {
	// Encode script as UTF-16LE base64 for PowerShell -EncodedCommand (zero escaping issues).
	u16 := utf16.Encode([]rune(script))
	raw := make([]byte, len(u16)*2)
	for i, v := range u16 {
		raw[i*2] = byte(v)
		raw[i*2+1] = byte(v >> 8)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)

	cmd := exec.Command("powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-STA",
		"-WindowStyle", "Hidden",
		"-EncodedCommand", encoded,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if len(envVars) > 0 {
		cmd.Env = append(cmd.Environ(), envVars...)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(stdout.String())
		}
		if errMsg == "" {
			errMsg = err.Error()
		}
		return "", fmt.Errorf("%s", errMsg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func queryBridgeStatus() BridgeStatus {
	const ps = `
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$procs = @(Get-Process -Name "OutputMessenger" -ErrorAction SilentlyContinue)
if ($procs.Count -eq 0) {
  @{ running = $false; processId = 0; openWindows = @(); error = "OutputMessenger.exe is not running" } | ConvertTo-Json -Compress
  exit 0
}
$p = $procs[0]
$cond = New-Object System.Windows.Automation.PropertyCondition(
  [System.Windows.Automation.AutomationElement]::ProcessIdProperty, $p.Id
)
$wins = [System.Windows.Automation.AutomationElement]::RootElement.FindAll(
  [System.Windows.Automation.TreeScope]::Children, $cond
)
$names = @()
foreach ($w in $wins) {
  $n = $w.Current.Name
  if ($n -and $n.Trim().Length -gt 0) { $names += $n.Trim() }
}
@{ running = $true; processId = $p.Id; openWindows = $names; error = "" } | ConvertTo-Json -Compress
`
	out, err := runHiddenPowerShell(ps)
	if err != nil {
		return BridgeStatus{Running: false, Error: err.Error()}
	}
	var st BridgeStatus
	if jsonErr := json.Unmarshal([]byte(out), &st); jsonErr != nil {
		return BridgeStatus{Running: false, Error: "Unable to parse bridge status"}
	}
	if st.OpenWindows == nil {
		st.OpenWindows = []string{}
	}
	return st
}

// bridgeSendViaUIA delivers a text message (or Output Messenger slash command like /b, /ack, /p)
// through the running OutputMessenger.exe client via Windows UI Automation.
func bridgeSendViaUIA(targetName, text string, isRoom bool) error {
	targetName = strings.TrimSpace(targetName)
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("message text is empty")
	}

	const ps = `
$ErrorActionPreference = "Stop"
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms

Add-Type @"
using System;
using System.Runtime.InteropServices;
public class OMWin32 {
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
}
"@

$target = $env:OM_TARGET
$msg    = $env:OM_MESSAGE
$isRoom = $env:OM_IS_ROOM -eq "1"

$prevHwnd = [OMWin32]::GetForegroundWindow()

$p = Get-Process -Name "OutputMessenger" -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $p) {
  throw "OutputMessenger.exe is not running. Start and log into Output Messenger first."
}

$root = [System.Windows.Automation.AutomationElement]::RootElement
$pidCond = New-Object System.Windows.Automation.PropertyCondition(
  [System.Windows.Automation.AutomationElement]::ProcessIdProperty, $p.Id
)

function Find-ChatWindow([string]$name) {
  $wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children, $pidCond)
  if (-not $name) {
    foreach ($w in $wins) {
      if ($w.Current.Name -and $w.Current.Name -notmatch "^Output Messenger") { return $w }
    }
    return $null
  }
  $lower = $name.ToLowerInvariant()
  foreach ($w in $wins) {
    $wn = [string]$w.Current.Name
    if ($wn -and $wn.ToLowerInvariant().Contains($lower)) { return $w }
  }
  return $null
}

function Find-InputBox($win) {
  $editCond = New-Object System.Windows.Automation.PropertyCondition(
    [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
    [System.Windows.Automation.ControlType]::Edit
  )
  $docCond = New-Object System.Windows.Automation.PropertyCondition(
    [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
    [System.Windows.Automation.ControlType]::Document
  )
  $orCond = New-Object System.Windows.Automation.OrCondition($editCond, $docCond)
  $all = $win.FindAll([System.Windows.Automation.TreeScope]::Descendants, $orCond)
  $best = $null
  $bestBottom = -99999
  foreach ($el in $all) {
    if (-not $el.Current.IsEnabled -or $el.Current.IsOffscreen) { continue }
    $rect = $el.Current.BoundingRectangle
    if ($rect.Width -lt 40 -or $rect.Height -lt 12) { continue }
    # Skip read-only history documents (they sit higher and larger, or are ValuePattern.IsReadOnly)
    $vp = $null
    if ($el.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
      if ($vp.Current.IsReadOnly) { continue }
    }
    if ($rect.Bottom -gt $bestBottom) {
      $bestBottom = $rect.Bottom
      $best = $el
    }
  }
  return $best
}

$chatWin = Find-ChatWindow $target

# If the target chat window is not already open, try opening it from Output Messenger's main window search bar.
if (-not $chatWin -and $target) {
  $wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children, $pidCond)
  $mainWin = $null
  foreach ($w in $wins) {
    $wn = [string]$w.Current.Name
    if ($wn -match "Output Messenger") { $mainWin = $w; break }
  }
  if ($mainWin) {
    $mh = [IntPtr]$mainWin.Current.NativeWindowHandle
    [OMWin32]::ShowWindow($mh, 9) | Out-Null
    [OMWin32]::SetForegroundWindow($mh) | Out-Null
    Start-Sleep -Milliseconds 180

    $editCond = New-Object System.Windows.Automation.PropertyCondition(
      [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
      [System.Windows.Automation.ControlType]::Edit
    )
    $searchBox = $mainWin.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $editCond)
    if ($searchBox) {
      $searchBox.SetFocus()
      Start-Sleep -Milliseconds 80
      [System.Windows.Forms.SendKeys]::SendWait("^a")
      [System.Windows.Forms.Clipboard]::SetText($target)
      [System.Windows.Forms.SendKeys]::SendWait("^v")
      Start-Sleep -Milliseconds 300
      [System.Windows.Forms.SendKeys]::SendWait("{DOWN}{ENTER}")
      Start-Sleep -Milliseconds 420
      $chatWin = Find-ChatWindow $target
    }
  }
}

if (-not $chatWin) {
  throw "Could not locate or open Output Messenger chat window for '$target'. Open that chat once in Output Messenger and retry."
}

$ch = [IntPtr]$chatWin.Current.NativeWindowHandle
[OMWin32]::ShowWindow($ch, 9) | Out-Null
[OMWin32]::SetForegroundWindow($ch) | Out-Null
Start-Sleep -Milliseconds 140

$inputEl = Find-InputBox $chatWin
if ($inputEl) {
  try { $inputEl.SetFocus() } catch {}
  Start-Sleep -Milliseconds 70
}

# Preserve existing clipboard text if possible
$hadClip = $false
$prevClip = $null
try {
  if ([System.Windows.Forms.Clipboard]::ContainsText()) {
    $prevClip = [System.Windows.Forms.Clipboard]::GetText()
    $hadClip = $true
  }
} catch {}

[System.Windows.Forms.Clipboard]::SetText($msg)
Start-Sleep -Milliseconds 40
[System.Windows.Forms.SendKeys]::SendWait("^v")
Start-Sleep -Milliseconds 70
[System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
Start-Sleep -Milliseconds 90

if ($hadClip -and $prevClip) {
  try { [System.Windows.Forms.Clipboard]::SetText($prevClip) } catch {}
}

# Restore focus back to OM Receiver
if ($prevHwnd -ne [IntPtr]::Zero) {
  [OMWin32]::SetForegroundWindow($prevHwnd) | Out-Null
}
Write-Output "OK"
`
	roomFlag := "0"
	if isRoom {
		roomFlag = "1"
	}
	_, err := runHiddenPowerShell(ps,
		"OM_TARGET="+targetName,
		"OM_MESSAGE="+text,
		"OM_IS_ROOM="+roomFlag,
	)
	return err
}

func bridgeSendFileViaUIA(targetName, filePath string, isRoom bool) error {
	targetName = strings.TrimSpace(targetName)
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return fmt.Errorf("file path is empty")
	}

	const ps = `
$ErrorActionPreference = "Stop"
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms

Add-Type @"
using System;
using System.Runtime.InteropServices;
public class OMWin32File {
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
}
"@

$target = $env:OM_TARGET
$fpath  = $env:OM_FILEPATH
if (-not (Test-Path -LiteralPath $fpath)) { throw "File not found: $fpath" }

$p = Get-Process -Name "OutputMessenger" -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $p) { throw "OutputMessenger.exe is not running." }

$root = [System.Windows.Automation.AutomationElement]::RootElement
$pidCond = New-Object System.Windows.Automation.PropertyCondition(
  [System.Windows.Automation.AutomationElement]::ProcessIdProperty, $p.Id
)
$wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children, $pidCond)
$chatWin = $null
$lower = $target.ToLowerInvariant()
foreach ($w in $wins) {
  $wn = [string]$w.Current.Name
  if ($wn -and $wn.ToLowerInvariant().Contains($lower)) { $chatWin = $w; break }
}
if (-not $chatWin) {
  throw "Open the chat with '$target' in Output Messenger first, then retry sending the file."
}

$ch = [IntPtr]$chatWin.Current.NativeWindowHandle
[OMWin32File]::ShowWindow($ch, 9) | Out-Null
[OMWin32File]::SetForegroundWindow($ch) | Out-Null
Start-Sleep -Milliseconds 160

$col = New-Object System.Collections.Specialized.StringCollection
$col.Add($fpath) | Out-Null
[System.Windows.Forms.Clipboard]::SetFileDropList($col)
Start-Sleep -Milliseconds 60
[System.Windows.Forms.SendKeys]::SendWait("^v")
Write-Output "OK"
`
	roomFlag := "0"
	if isRoom {
		roomFlag = "1"
	}
	_, err := runHiddenPowerShell(ps,
		"OM_TARGET="+targetName,
		"OM_FILEPATH="+filePath,
		"OM_IS_ROOM="+roomFlag,
	)
	return err
}

func bridgeOpenOfficialWindow(targetName string) error {
	const ps = `
$ErrorActionPreference = "Stop"
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
Add-Type @"
using System;
using System.Runtime.InteropServices;
public class OMWin32Focus {
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
}
"@
$target = $env:OM_TARGET
$p = Get-Process -Name "OutputMessenger" -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $p) { throw "OutputMessenger.exe is not running." }

$root = [System.Windows.Automation.AutomationElement]::RootElement
$pidCond = New-Object System.Windows.Automation.PropertyCondition(
  [System.Windows.Automation.AutomationElement]::ProcessIdProperty, $p.Id
)
$wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children, $pidCond)
$chosen = $null
if ($target) {
  $lower = $target.ToLowerInvariant()
  foreach ($w in $wins) {
    $wn = [string]$w.Current.Name
    if ($wn -and $wn.ToLowerInvariant().Contains($lower)) { $chosen = $w; break }
  }
}
if (-not $chosen -and $wins.Count -gt 0) { $chosen = $wins[0] }
if (-not $chosen) { throw "No Output Messenger window found." }
$h = [IntPtr]$chosen.Current.NativeWindowHandle
[OMWin32Focus]::ShowWindow($h, 9) | Out-Null
[OMWin32Focus]::SetForegroundWindow($h) | Out-Null
Write-Output "OK"
`
	_, err := runHiddenPowerShell(ps, "OM_TARGET="+strings.TrimSpace(targetName))
	return err
}
