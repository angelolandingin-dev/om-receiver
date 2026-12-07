//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unicode/utf16"
)

type SendRequest struct {
	TargetName string `json:"targetName"`
	TargetType string `json:"targetType"` // "dm" or "room"
	Message    string `json:"message"`
	Mode       string `json:"mode"` // "chat", "buzz", "ack", "file", "status", "open"
	FilePath   string `json:"filePath"`
	StatusText string `json:"statusText"`
}

type SendResult struct {
	OK      bool   `json:"ok"`
	Detail  string `json:"detail"`
	Window  string `json:"window"`
	Method  string `json:"method"`
}

type BridgeDiagnostics struct {
	ProcessFound bool     `json:"processFound"`
	PID          int      `json:"pid"`
	Windows      []string `json:"windows"`
	Details      string   `json:"details"`
}

func encodePowerShellUTF16LE(script string) string {
	u16 := utf16.Encode([]rune(script))
	b := make([]byte, len(u16)*2)
	for i, v := range u16 {
		b[i*2] = byte(v)
		b[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func runHiddenPowerShell(script string, extraEnv []string) (string, error) {
	encoded := encodePowerShellUTF16LE(script)
	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-WindowStyle", "Hidden",
		"-STA",
		"-EncodedCommand", encoded,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), extraEnv...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	outStr := strings.TrimSpace(stdout.String())
	if err != nil {
		errStr := strings.TrimSpace(stderr.String())
		if outStr != "" {
			return outStr, fmt.Errorf("%s (%v)", outStr, err)
		}
		if errStr != "" {
			return "", fmt.Errorf("%s", errStr)
		}
		return "", err
	}
	return outStr, nil
}

const psSendBridgeScript = `
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms

Add-Type @"
using System;
using System.Runtime.InteropServices;
public class Win32Focus {
    [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
    [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
    [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr hWnd);
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
}
"@

$target     = $env:OM_TARGET
$mode       = $env:OM_MODE
$msgText    = $env:OM_MESSAGE
$filePath   = $env:OM_FILE
$statusText = $env:OM_STATUS
$callerPid  = [int]$env:OM_CALLER_PID

function Focus-Window([IntPtr]$hwnd) {
    if ($hwnd -eq [IntPtr]::Zero) { return }
    if ([Win32Focus]::IsIconic($hwnd)) {
        [void][Win32Focus]::ShowWindow($hwnd, 9)
    } else {
        [void][Win32Focus]::ShowWindow($hwnd, 5)
    }
    [void][Win32Focus]::SetForegroundWindow($hwnd)
    Start-Sleep -Milliseconds 90
}

function Restore-Caller {
    try {
        if ($callerPid -gt 0) {
            $me = Get-Process -Id $callerPid -ErrorAction SilentlyContinue
            if ($me -and $me.MainWindowHandle -ne [IntPtr]::Zero) {
                [void][Win32Focus]::SetForegroundWindow($me.MainWindowHandle)
            }
        }
    } catch {}
}

function Get-OMWindows([int[]]$pids) {
    $all = @()
    foreach ($id in $pids) {
        $cond = New-Object System.Windows.Automation.PropertyCondition(
            [System.Windows.Automation.AutomationElement]::ProcessIdProperty, $id
        )
        $wins = [System.Windows.Automation.AutomationElement]::RootElement.FindAll(
            [System.Windows.Automation.TreeScope]::Children, $cond
        )
        foreach ($w in $wins) { $all += $w }
    }
    return $all
}

function Find-TargetChatWindow([object[]]$wins, [string]$name) {
    if ([string]::IsNullOrWhiteSpace($name)) { return $null }
    $needle = $name.Trim().ToLowerInvariant()
    foreach ($w in $wins) {
        $t = ($w.Current.Name + "").Trim().ToLowerInvariant()
        if ($t -eq $needle -or $t.StartsWith($needle + " ") -or $t.StartsWith($needle + " -") -or ($t.Contains($needle) -and -not $t.StartsWith("output messenger"))) {
            return $w
        }
    }
    return $null
}

function Find-MainWindow([object[]]$wins) {
    foreach ($w in $wins) {
        $t = ($w.Current.Name + "").Trim().ToLowerInvariant()
        if ($t -like "*output messenger*") { return $w }
    }
    if ($wins.Count -gt 0) { return $wins[0] }
    return $null
}

function Find-InputControl($win) {
    $cEdit = New-Object System.Windows.Automation.PropertyCondition(
        [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
        [System.Windows.Automation.ControlType]::Edit
    )
    $cDoc = New-Object System.Windows.Automation.PropertyCondition(
        [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
        [System.Windows.Automation.ControlType]::Document
    )
    $orCond = New-Object System.Windows.Automation.OrCondition($cEdit, $cDoc)
    $nodes = $win.FindAll([System.Windows.Automation.TreeScope]::Descendants, $orCond)

    $candidates = @()
    foreach ($n in $nodes) {
        try {
            if (-not $n.Current.IsEnabled) { continue }
            if ($n.Current.IsOffscreen) { continue }
            $rect = $n.Current.BoundingRectangle
            if ($rect.Width -lt 40 -or $rect.Height -lt 14) { continue }
            $ro = $false
            $vp = $null
            if ($n.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
                if ($vp.Current.IsReadOnly) { $ro = $true }
            }
            if ($ro) { continue }
            $candidates += [PSCustomObject]@{ El = $n; Bottom = $rect.Bottom; Top = $rect.Top; Area = ($rect.Width * $rect.Height) }
        } catch {}
    }
    if ($candidates.Count -eq 0) { return $null }
    # The message composer box is always the lowest writable Edit/Document control in a chat window
    return ($candidates | Sort-Object Bottom -Descending | Select-Object -First 1).El
}

function Try-OpenChatFromMain($mainWin, [string]$name) {
    if (-not $mainWin -or [string]::IsNullOrWhiteSpace($name)) { return $false }
    Focus-Window ([IntPtr]$mainWin.Current.NativeWindowHandle)

    # First try clicking a matching ListItem/TreeItem directly
    $cList = New-Object System.Windows.Automation.PropertyCondition(
        [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
        [System.Windows.Automation.ControlType]::ListItem
    )
    $cTree = New-Object System.Windows.Automation.PropertyCondition(
        [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
        [System.Windows.Automation.ControlType]::TreeItem
    )
    $items = $mainWin.FindAll([System.Windows.Automation.TreeScope]::Descendants, (New-Object System.Windows.Automation.OrCondition($cList, $cTree)))
    $needle = $name.Trim().ToLowerInvariant()
    foreach ($it in $items) {
        $n = ($it.Current.Name + "").Trim().ToLowerInvariant()
        if ($n -eq $needle -or $n.Contains($needle)) {
            $inv = $null
            if ($it.TryGetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern, [ref]$inv)) {
                $inv.Invoke()
                Start-Sleep -Milliseconds 350
                return $true
            }
            $sel = $null
            if ($it.TryGetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern, [ref]$sel)) {
                $sel.Select()
                Start-Sleep -Milliseconds 120
                [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
                Start-Sleep -Milliseconds 350
                return $true
            }
        }
    }

    # Fallback: use the search Edit box inside the main Output Messenger window
    $cEdit = New-Object System.Windows.Automation.PropertyCondition(
        [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
        [System.Windows.Automation.ControlType]::Edit
    )
    $edits = $mainWin.FindAll([System.Windows.Automation.TreeScope]::Descendants, $cEdit)
    foreach ($e in $edits) {
        if ($e.Current.IsEnabled -and -not $e.Current.IsOffscreen) {
            try {
                $e.SetFocus()
                Start-Sleep -Milliseconds 80
                $vp = $null
                if ($e.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
                    $vp.SetValue($name)
                } else {
                    [System.Windows.Forms.SendKeys]::SendWait("^a")
                    [System.Windows.Forms.Clipboard]::SetText($name)
                    [System.Windows.Forms.SendKeys]::SendWait("^v")
                }
                Start-Sleep -Milliseconds 250
                [System.Windows.Forms.SendKeys]::SendWait("{DOWN}{ENTER}")
                Start-Sleep -Milliseconds 450
                return $true
            } catch {}
        }
    }
    return $false
}

$procs = @(Get-Process -Name "OutputMessenger" -ErrorAction SilentlyContinue)
if ($procs.Count -eq 0) {
    @{ ok = $false; detail = "OutputMessenger.exe is not running. Launch and log into Output Messenger first." } | ConvertTo-Json -Compress
    exit 0
}
$pids = @($procs | ForEach-Object { $_.Id })
$wins = @(Get-OMWindows $pids)

$mainWin = Find-MainWindow $wins
$chatWin = Find-TargetChatWindow $wins $target

if ($mode -eq "open") {
    if (-not $chatWin -and $target) {
        [void](Try-OpenChatFromMain $mainWin $target)
        $wins = @(Get-OMWindows $pids)
        $chatWin = Find-TargetChatWindow $wins $target
    }
    if ($chatWin) {
        Focus-Window ([IntPtr]$chatWin.Current.NativeWindowHandle)
        @{ ok = $true; detail = "Focused chat window in Output Messenger"; window = $chatWin.Current.Name; method = "open" } | ConvertTo-Json -Compress
        exit 0
    } elseif ($mainWin) {
        Focus-Window ([IntPtr]$mainWin.Current.NativeWindowHandle)
        @{ ok = $true; detail = "Focused Output Messenger main window"; window = $mainWin.Current.Name; method = "open-main" } | ConvertTo-Json -Compress
        exit 0
    }
    @{ ok = $false; detail = "Could not find an Output Messenger window to focus." } | ConvertTo-Json -Compress
    exit 0
}

# Prepare payload text for slash-command modes
$payload = $msgText
if ($mode -eq "buzz") {
    $payload = "/b"
} elseif ($mode -eq "ack") {
    if ($payload.StartsWith("/ack")) { $payload = $payload } else { $payload = "/ack " + $payload }
} elseif ($mode -eq "status") {
    $payload = "/p " + $statusText
}

# Try to find or open the target chat window
if (-not $chatWin -and $target) {
    [void](Try-OpenChatFromMain $mainWin $target)
    for ($attempt = 0; $attempt -lt 6; $attempt++) {
        $wins = @(Get-OMWindows $pids)
        $chatWin = Find-TargetChatWindow $wins $target
        if ($chatWin) { break }
        Start-Sleep -Milliseconds 180
    }
}

# If status mode or fallback DM via /c command, any open chat window works
$method = "direct-chat"
if (-not $chatWin -and ($mode -eq "status" -or $mode -eq "chat")) {
    foreach ($w in $wins) {
        $t = ($w.Current.Name + "").Trim().ToLowerInvariant()
        if ($t -and -not $t.StartsWith("output messenger")) {
            $inp = Find-InputControl $w
            if ($inp) {
                $chatWin = $w
                if ($mode -eq "chat" -and $target) {
                    $payload = "/c $target $msgText"
                    $method = "slash-c"
                } else {
                    $method = "any-chat"
                }
                break
            }
        }
    }
}

if (-not $chatWin) {
    Restore-Caller
    @{ ok = $false; detail = "Could not locate or open a chat window for '$target'. Open that chat once in Output Messenger (minimized is fine) and try again." } | ConvertTo-Json -Compress
    exit 0
}

Focus-Window ([IntPtr]$chatWin.Current.NativeWindowHandle)
$inputEl = Find-InputControl $chatWin
if (-not $inputEl) {
    Restore-Caller
    @{ ok = $false; detail = "Found window '$($chatWin.Current.Name)' but could not locate its text input box." } | ConvertTo-Json -Compress
    exit 0
}

# Backup clipboard text
$hadClip = $false
$prevClip = $null
try {
    if ([System.Windows.Forms.Clipboard]::ContainsText()) {
        $prevClip = [System.Windows.Forms.Clipboard]::GetText()
        $hadClip = $true
    }
} catch {}

try {
    $inputEl.SetFocus()
    Start-Sleep -Milliseconds 70

    if ($mode -eq "file") {
        if (-not (Test-Path -LiteralPath $filePath)) {
            throw "File not found: $filePath"
        }
        $files = New-Object System.Collections.Specialized.StringCollection
        [void]$files.Add($filePath)
        [System.Windows.Forms.Clipboard]::SetFileDropList($files)
        Start-Sleep -Milliseconds 60
        [System.Windows.Forms.SendKeys]::SendWait("^v")
        Start-Sleep -Milliseconds 200
        [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
    } else {
        [System.Windows.Forms.Clipboard]::SetText($payload)
        Start-Sleep -Milliseconds 50
        [System.Windows.Forms.SendKeys]::SendWait("^v")
        Start-Sleep -Milliseconds 60
        [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
    }
    Start-Sleep -Milliseconds 100
} finally {
    if ($hadClip -and $null -ne $prevClip) {
        try { [System.Windows.Forms.Clipboard]::SetText($prevClip) } catch {}
    }
    Restore-Caller
}

@{ ok = $true; detail = "Sent via Output Messenger"; window = $chatWin.Current.Name; method = $method } | ConvertTo-Json -Compress
`

const psDiagnoseScript = `
$ErrorActionPreference = 'SilentlyContinue'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes
$procs = @(Get-Process -Name "OutputMessenger")
if ($procs.Count -eq 0) {
    @{ processFound = $false; pid = 0; windows = @(); details = "OutputMessenger.exe is not running" } | ConvertTo-Json -Compress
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
    $names += ("{0} [{1}]" -f $w.Current.Name, $w.Current.FrameworkId)
}
@{ processFound = $true; pid = $p.Id; windows = $names; details = "Detected $($names.Count) Output Messenger window(s)" } | ConvertTo-Json -Compress
`

func sendViaOutputMessenger(req SendRequest) (SendResult, error) {
	if req.Mode == "" {
		req.Mode = "chat"
	}
	env := []string{
		"OM_TARGET=" + req.TargetName,
		"OM_MODE=" + req.Mode,
		"OM_MESSAGE=" + req.Message,
		"OM_FILE=" + req.FilePath,
		"OM_STATUS=" + req.StatusText,
		fmt.Sprintf("OM_CALLER_PID=%d", os.Getpid()),
	}

	raw, err := runHiddenPowerShell(psSendBridgeScript, env)
	if err != nil {
		return SendResult{OK: false, Detail: err.Error()}, err
	}

	var res SendResult
	if jsonErr := json.Unmarshal([]byte(raw), &res); jsonErr != nil {
		return SendResult{OK: false, Detail: "Unexpected bridge output: " + raw}, jsonErr
	}
	if !res.OK {
		return res, fmt.Errorf("%s", res.Detail)
	}
	return res, nil
}

func diagnoseOutputMessengerBridge() (BridgeDiagnostics, error) {
	raw, err := runHiddenPowerShell(psDiagnoseScript, nil)
	if err != nil {
		return BridgeDiagnostics{Details: err.Error()}, err
	}
	var diag BridgeDiagnostics
	if jsonErr := json.Unmarshal([]byte(raw), &diag); jsonErr != nil {
		return BridgeDiagnostics{Details: raw}, jsonErr
	}
	return diag, nil
}
