//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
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

func runHiddenPowerShell(script string, extraEnv []string) (string, error) {
	tmpFile, err := os.CreateTemp("", "om-bridge-*.ps1")
	if err != nil {
		return "", fmt.Errorf("failed to create temp bridge script: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.WriteString("\xef\xbb\xbf" + script); err != nil {
		tmpFile.Close()
		return "", fmt.Errorf("failed to write temp bridge script: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("failed to close temp bridge script: %w", err)
	}

	cmd := exec.Command(
		"powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-WindowStyle", "Hidden",
		"-STA",
		"-File", tmpPath,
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
using System.Text;
using System.Collections.Generic;
using System.Runtime.InteropServices;

public class Win32Bridge {
    public delegate bool EnumWindowsProc(IntPtr hWnd, IntPtr lParam);

    [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr hWnd);
    [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr hWnd, int nCmdShow);
    [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr hWnd);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hWnd);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumWindowsProc lpEnumFunc, IntPtr lParam);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint lpdwProcessId);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr hWnd, StringBuilder lpString, int nMaxCount);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr hWnd, StringBuilder lpClassName, int nMaxCount);
    [DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr hWnd, out RECT lpRect);
    [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr hWnd, uint Msg, IntPtr wParam, IntPtr lParam);
    [DllImport("user32.dll")] public static extern bool SetCursorPos(int X, int Y);
    [DllImport("user32.dll")] public static extern void mouse_event(uint dwFlags, uint dx, uint dy, uint dwData, UIntPtr dwExtraInfo);

    [StructLayout(LayoutKind.Sequential)]
    public struct RECT { public int Left, Top, Right, Bottom; }

    public static List<IntPtr> FindProcessWindows(int[] pids) {
        var pidSet = new HashSet<uint>();
        foreach (int p in pids) pidSet.Add((uint)p);
        var result = new List<IntPtr>();
        EnumWindows((hWnd, lParam) => {
            uint pid;
            GetWindowThreadProcessId(hWnd, out pid);
            if (pidSet.Contains(pid)) {
                var sbCls = new StringBuilder(128);
                GetClassName(hWnd, sbCls, 128);
                if (sbCls.ToString().StartsWith("WindowsForms10.Window")) {
                    result.Add(hWnd);
                }
            }
            return true;
        }, IntPtr.Zero);
        return result;
    }

    public static string GetTitle(IntPtr hWnd) {
        var sb = new StringBuilder(256);
        GetWindowText(hWnd, sb, 256);
        return sb.ToString();
    }

    public static void ClickHwndCenter(IntPtr hWnd) {
        RECT r;
        GetClientRect(hWnd, out r);
        int x = Math.Max(1, (r.Right - r.Left) / 2);
        int y = Math.Max(1, (r.Bottom - r.Top) / 2);
        IntPtr lParam = (IntPtr)((y << 16) | (x & 0xFFFF));
        PostMessage(hWnd, 0x0201, (IntPtr)1, lParam); // WM_LBUTTONDOWN
        PostMessage(hWnd, 0x0202, IntPtr.Zero, lParam); // WM_LBUTTONUP
    }

    public static void ClickScreen(int x, int y, bool doubleClick) {
        SetCursorPos(x, y);
        mouse_event(0x0002, 0, 0, 0, UIntPtr.Zero); // LEFTDOWN
        mouse_event(0x0004, 0, 0, 0, UIntPtr.Zero); // LEFTUP
        if (doubleClick) {
            System.Threading.Thread.Sleep(50);
            mouse_event(0x0002, 0, 0, 0, UIntPtr.Zero);
            mouse_event(0x0004, 0, 0, 0, UIntPtr.Zero);
        }
    }
}
"@

$target     = ($env:OM_TARGET + "").Trim()
$mode       = ($env:OM_MODE + "").Trim().ToLowerInvariant()
$msgText    = $env:OM_MESSAGE
$filePath   = $env:OM_FILE
$statusText = ($env:OM_STATUS + "").Trim()
$callerPid  = [int]$env:OM_CALLER_PID

function Focus-Window([IntPtr]$hwnd) {
    if ($hwnd -eq [IntPtr]::Zero) { return }
    if ([Win32Bridge]::IsIconic($hwnd)) {
        [void][Win32Bridge]::ShowWindow($hwnd, 9) # SW_RESTORE
    } else {
        [void][Win32Bridge]::ShowWindow($hwnd, 5) # SW_SHOW
    }
    [void][Win32Bridge]::SetForegroundWindow($hwnd)
    Start-Sleep -Milliseconds 110
}

function Restore-Caller {
    try {
        if ($callerPid -gt 0) {
            $me = Get-Process -Id $callerPid -ErrorAction SilentlyContinue
            if ($me -and $me.MainWindowHandle -ne [IntPtr]::Zero) {
                [void][Win32Bridge]::SetForegroundWindow($me.MainWindowHandle)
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

function Ensure-OMVisible([int[]]$pids) {
    $wins = @(Get-OMWindows $pids)
    if ($wins.Count -gt 0) { return $wins }

    # Output Messenger may be hidden in the system tray; restore via Win32 EnumWindows
    $hwnds = [Win32Bridge]::FindProcessWindows($pids)
    $picked = [IntPtr]::Zero
    foreach ($h in $hwnds) {
        $t = ([Win32Bridge]::GetTitle($h) + "").Trim().ToLowerInvariant()
        if ($t -like "*output messenger*") {
            $picked = $h
            break
        }
    }
    if ($picked -eq [IntPtr]::Zero -and $hwnds.Count -gt 0) {
        $picked = $hwnds[0]
    }
    if ($picked -ne [IntPtr]::Zero) {
        [void][Win32Bridge]::ShowWindow($picked, 9)
        [void][Win32Bridge]::ShowWindow($picked, 5)
        [void][Win32Bridge]::SetForegroundWindow($picked)
        Start-Sleep -Milliseconds 250
        $wins = @(Get-OMWindows $pids)
    }
    return $wins
}

function Find-MainWindow([object[]]$wins) {
    foreach ($w in $wins) {
        $t = ($w.Current.Name + "").Trim().ToLowerInvariant()
        if ($t -like "*output messenger*") { return $w }
    }
    if ($wins.Count -gt 0) { return $wins[0] }
    return $null
}

function Find-SeparateChatWindow([object[]]$wins, [string]$name) {
    if ([string]::IsNullOrWhiteSpace($name)) { return $null }
    $needle = $name.Trim().ToLowerInvariant()
    foreach ($w in $wins) {
        $t = ($w.Current.Name + "").Trim().ToLowerInvariant()
        if ($t -like "*output messenger*") { continue }
        if ($t -eq $needle -or $t.StartsWith($needle + " ") -or $t.StartsWith($needle + " -") -or $t.Contains($needle)) {
            return $w
        }
    }
    return $null
}

function Find-ByAutoId($root, [string]$autoId, [switch]$RequireVisible) {
    if (-not $root) { return $null }
    $cond = New-Object System.Windows.Automation.PropertyCondition(
        [System.Windows.Automation.AutomationElement]::AutomationIdProperty, $autoId
    )
    $nodes = $root.FindAll([System.Windows.Automation.TreeScope]::Descendants, $cond)
    $fallback = $null
    foreach ($n in $nodes) {
        try {
            if (-not $n.Current.IsEnabled) { continue }
            $rect = $n.Current.BoundingRectangle
            $visible = (-not $n.Current.IsOffscreen) -and ($rect.Width -gt 2) -and ($rect.Height -gt 2)
            if ($visible) { return $n }
            if (-not $RequireVisible -and -not $fallback) { $fallback = $n }
        } catch {}
    }
    return $fallback
}

function Click-Element($el, [switch]$DoubleClick) {
    if (-not $el) { return $false }
    try {
        $hwnd = [IntPtr]$el.Current.NativeWindowHandle
        if ($hwnd -ne [IntPtr]::Zero -and -not $DoubleClick) {
            [Win32Bridge]::ClickHwndCenter($hwnd)
            return $true
        }
    } catch {}
    try {
        $rect = $el.Current.BoundingRectangle
        if ($rect.Width -gt 1 -and $rect.Height -gt 1) {
            $cx = [int]($rect.Left + ($rect.Width / 2))
            $cy = [int]($rect.Top + ($rect.Height / 2))
            [Win32Bridge]::ClickScreen($cx, $cy, [bool]$DoubleClick)
            return $true
        }
    } catch {}
    return $false
}

function Find-TxtSend($win) {
    if (-not $win) { return $null }
    # Exact WinForms Control.Name in OutputMessenger.ChatMaster is txtSend (OM.Common.UndoTextBox)
    $exact = Find-ByAutoId $win "txtSend" -RequireVisible
    if ($exact) { return $exact }

    # Fallback: lowest writable Edit control, explicitly excluding search/status/log-search boxes
    $cEdit = New-Object System.Windows.Automation.PropertyCondition(
        [System.Windows.Automation.AutomationElement]::ControlTypeProperty,
        [System.Windows.Automation.ControlType]::Edit
    )
    $nodes = $win.FindAll([System.Windows.Automation.TreeScope]::Descendants, $cEdit)
    $skipIds = @("txtSearch", "txtPersonalmsg", "txtSearchLog", "txtCmdArgTooltip")
    $candidates = @()
    foreach ($n in $nodes) {
        try {
            if (-not $n.Current.IsEnabled -or $n.Current.IsOffscreen) { continue }
            $aid = ($n.Current.AutomationId + "").Trim()
            if ($skipIds -contains $aid) { continue }
            $rect = $n.Current.BoundingRectangle
            if ($rect.Width -lt 40 -or $rect.Height -lt 14) { continue }
            $vp = $null
            if ($n.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
                if ($vp.Current.IsReadOnly) { continue }
            }
            $candidates += [PSCustomObject]@{ El = $n; Bottom = $rect.Bottom }
        } catch {}
    }
    if ($candidates.Count -eq 0) { return $null }
    return ($candidates | Sort-Object Bottom -Descending | Select-Object -First 1).El
}

function Get-ElementText($el) {
    $parts = @()
    try {
        $n = ($el.Current.Name + "").Trim()
        if ($n) { $parts += $n }
    } catch {}
    try {
        $vp = $null
        if ($el.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
            $v = ($vp.Current.Value + "").Trim()
            if ($v -and $v -ne "(null)") { $parts += $v }
        }
    } catch {}
    return ($parts -join " ").Trim()
}

function Select-TargetInFilterGrid($mainWin, [string]$name) {
    $grid = Find-ByAutoId $mainWin "dgvFilterUsers" -RequireVisible
    if (-not $grid) { return $false }

    $needle = $name.Trim().ToLowerInvariant()
    $all = $grid.FindAll([System.Windows.Automation.TreeScope]::Descendants, [System.Windows.Automation.Condition]::TrueCondition)

    $exactEl = $null
    $partialEl = $null
    foreach ($el in $all) {
        try {
            if ($el.Current.IsOffscreen) { continue }
            $rect = $el.Current.BoundingRectangle
            if ($rect.Width -lt 20 -or $rect.Height -lt 12) { continue }
            $txt = (Get-ElementText $el).ToLowerInvariant()
            if (-not $txt) { continue }
            # Skip section header rows in dgvFilterUsers
            if ($txt -match '^(users|chat rooms|departments|custom groups|ai chats|messages|recent)(\s*\(\d+\))?$') { continue }
            if ($txt -eq $needle) {
                $exactEl = $el
                break
            }
            if (-not $partialEl -and $txt.Contains($needle)) {
                $partialEl = $el
            }
        } catch {}
    }

    $match = if ($exactEl) { $exactEl } else { $partialEl }
    if ($match) {
        [void](Click-Element $match -DoubleClick)
        Start-Sleep -Milliseconds 320
        return $true
    }
    return $false
}

function Open-ChatViaMainSearch($mainWin, [string]$name) {
    if (-not $mainWin -or [string]::IsNullOrWhiteSpace($name)) { return $false }
    Focus-Window ([IntPtr]$mainWin.Current.NativeWindowHandle)

    $searchBox = Find-ByAutoId $mainWin "txtSearch" -RequireVisible
    if (-not $searchBox) {
        $lblSearch = Find-ByAutoId $mainWin "lblSearch"
        if ($lblSearch) {
            [void](Click-Element $lblSearch)
            Start-Sleep -Milliseconds 140
            $searchBox = Find-ByAutoId $mainWin "txtSearch" -RequireVisible
        }
    }
    if (-not $searchBox) {
        $searchBox = Find-ByAutoId $mainWin "txtSearch"
    }
    if (-not $searchBox) { return $false }

    try {
        $searchBox.SetFocus()
        Start-Sleep -Milliseconds 70
        $vp = $null
        if ($searchBox.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
            $vp.SetValue("")
            Start-Sleep -Milliseconds 40
            $vp.SetValue($name)
        } else {
            [System.Windows.Forms.SendKeys]::SendWait("^a")
            [System.Windows.Forms.Clipboard]::SetText($name)
            [System.Windows.Forms.SendKeys]::SendWait("^v")
        }
        Start-Sleep -Milliseconds 380

        $opened = Select-TargetInFilterGrid $mainWin $name
        if (-not $opened) {
            # Fallback keyboard selection from txtSearch -> dgvFilterUsers
            [System.Windows.Forms.SendKeys]::SendWait("{DOWN}{ENTER}")
            Start-Sleep -Milliseconds 350
        }

        $closeSearch = Find-ByAutoId $mainWin "lblCloseSearch" -RequireVisible
        if ($closeSearch) {
            [void](Click-Element $closeSearch)
            Start-Sleep -Milliseconds 80
        }
        return $true
    } catch {
        return $false
    }
}

$procs = @(Get-Process -Name "OutputMessenger" -ErrorAction SilentlyContinue)
if ($procs.Count -eq 0) {
    @{ ok = $false; detail = "OutputMessenger.exe is not running. Launch and log into Output Messenger first." } | ConvertTo-Json -Compress
    exit 0
}
$pids = @($procs | ForEach-Object { $_.Id })
$wins = @(Ensure-OMVisible $pids)
$mainWin = Find-MainWindow $wins

if (-not $mainWin) {
    Restore-Caller
    @{ ok = $false; detail = "OutputMessenger.exe is running (PID $($pids[0])) but its window could not be restored from tray." } | ConvertTo-Json -Compress
    exit 0
}

# Backup clipboard text before any clipboard operations
$hadClip = $false
$prevClip = $null
try {
    if ([System.Windows.Forms.Clipboard]::ContainsText()) {
        $prevClip = [System.Windows.Forms.Clipboard]::GetText()
        $hadClip = $true
    }
} catch {}

try {
    # Mode: status (update personal message in frmMain.txtPersonalmsg)
    if ($mode -eq "status") {
        Focus-Window ([IntPtr]$mainWin.Current.NativeWindowHandle)
        $pmBox = Find-ByAutoId $mainWin "txtPersonalmsg" -RequireVisible
        if (-not $pmBox) {
            $lblPm = Find-ByAutoId $mainWin "lblPersonalmsg"
            if ($lblPm) {
                [void](Click-Element $lblPm)
                Start-Sleep -Milliseconds 140
                $pmBox = Find-ByAutoId $mainWin "txtPersonalmsg" -RequireVisible
            }
        }
        if (-not $pmBox) {
            Restore-Caller
            @{ ok = $false; detail = "Could not locate txtPersonalmsg in Output Messenger main window." } | ConvertTo-Json -Compress
            exit 0
        }
        $pmBox.SetFocus()
        Start-Sleep -Milliseconds 70
        [System.Windows.Forms.SendKeys]::SendWait("^a")
        [System.Windows.Forms.Clipboard]::SetText($statusText)
        Start-Sleep -Milliseconds 40
        [System.Windows.Forms.SendKeys]::SendWait("^v")
        Start-Sleep -Milliseconds 60
        [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
        Start-Sleep -Milliseconds 100
        Restore-Caller
        @{ ok = $true; detail = "Updated personal status in Output Messenger"; window = $mainWin.Current.Name; method = "txtPersonalmsg" } | ConvertTo-Json -Compress
        exit 0
    }

    # Locate or open target chat (supports both Multi-Window and Tabbed WindowView inside frmMain)
    $chatWin = Find-SeparateChatWindow $wins $target
    $method = "separate-window"

    if (-not $chatWin) {
        if ($target) {
            [void](Open-ChatViaMainSearch $mainWin $target)
            Start-Sleep -Milliseconds 200
            $wins = @(Get-OMWindows $pids)
            $chatWin = Find-SeparateChatWindow $wins $target
        }
        if ($chatWin) {
            $method = "search-popup"
        } else {
            # Tabbed mode: ChatMaster is hosted inside frmMain (pnlChatDetail)
            $mainWin = Find-MainWindow $wins
            if ($mainWin -and (Find-TxtSend $mainWin)) {
                $chatWin = $mainWin
                $method = "tabbed-main"
            }
        }
    }

    if ($mode -eq "open") {
        if ($chatWin) {
            Focus-Window ([IntPtr]$chatWin.Current.NativeWindowHandle)
            @{ ok = $true; detail = "Opened chat in Output Messenger"; window = $chatWin.Current.Name; method = $method } | ConvertTo-Json -Compress
            exit 0
        }
        Focus-Window ([IntPtr]$mainWin.Current.NativeWindowHandle)
        @{ ok = $true; detail = "Focused Output Messenger main window"; window = $mainWin.Current.Name; method = "open-main" } | ConvertTo-Json -Compress
        exit 0
    }

    if (-not $chatWin) {
        Restore-Caller
        @{ ok = $false; detail = "Could not open chat for '$target' (txtSend not found in Output Messenger)." } | ConvertTo-Json -Compress
        exit 0
    }

    Focus-Window ([IntPtr]$chatWin.Current.NativeWindowHandle)

    if ($mode -eq "buzz") {
        $buzzBtn = Find-ByAutoId $chatWin "picBuzz" -RequireVisible
        if (-not $buzzBtn) {
            Restore-Caller
            @{ ok = $false; detail = "Found chat window '$($chatWin.Current.Name)' but could not locate picBuzz button." } | ConvertTo-Json -Compress
            exit 0
        }
        [void](Click-Element $buzzBtn)
        Start-Sleep -Milliseconds 120
        Restore-Caller
        @{ ok = $true; detail = "Sent Buzz via Output Messenger"; window = $chatWin.Current.Name; method = "$method+picBuzz" } | ConvertTo-Json -Compress
        exit 0
    }

    $inputEl = Find-TxtSend $chatWin
    if (-not $inputEl) {
        Restore-Caller
        @{ ok = $false; detail = "Found window '$($chatWin.Current.Name)' but could not locate txtSend input box." } | ConvertTo-Json -Compress
        exit 0
    }

    if ($mode -eq "ack") {
        $ackBtn = Find-ByAutoId $chatWin "picAcknowledgment" -RequireVisible
        if ($ackBtn) {
            [void](Click-Element $ackBtn)
            Start-Sleep -Milliseconds 100
        }
    }

    $inputEl.SetFocus()
    Start-Sleep -Milliseconds 80

    if ($mode -eq "file") {
        if (-not (Test-Path -LiteralPath $filePath)) {
            throw "File not found: $filePath"
        }
        $files = New-Object System.Collections.Specialized.StringCollection
        [void]$files.Add($filePath)
        [System.Windows.Forms.Clipboard]::SetFileDropList($files)
        Start-Sleep -Milliseconds 70
        [System.Windows.Forms.SendKeys]::SendWait("^v")
        Start-Sleep -Milliseconds 220
        [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
    } else {
        [System.Windows.Forms.Clipboard]::SetText($msgText)
        Start-Sleep -Milliseconds 50
        [System.Windows.Forms.SendKeys]::SendWait("^v")
        Start-Sleep -Milliseconds 70
        [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
    }
    Start-Sleep -Milliseconds 100

    @{ ok = $true; detail = "Sent via Output Messenger"; window = $chatWin.Current.Name; method = $method } | ConvertTo-Json -Compress
} finally {
    if ($hadClip -and $null -ne $prevClip) {
        try { [System.Windows.Forms.Clipboard]::SetText($prevClip) } catch {}
    }
    if ($mode -ne "open") {
        Restore-Caller
    }
}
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
$foundControls = @()
$probeIds = @("txtSearch", "lblSearch", "dgvFilterUsers", "txtSend", "picBuzz", "picAcknowledgment", "txtPersonalmsg")
foreach ($w in $wins) {
    $names += ("{0} [{1}]" -f $w.Current.Name, $w.Current.FrameworkId)
    foreach ($id in $probeIds) {
        $c = New-Object System.Windows.Automation.PropertyCondition(
            [System.Windows.Automation.AutomationElement]::AutomationIdProperty, $id
        )
        $el = $w.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $c)
        if ($el) {
            $vis = if ($el.Current.IsOffscreen) { "hidden" } else { "visible" }
            $foundControls += "$id($vis)"
        }
    }
}
$ctrlSummary = if ($foundControls.Count -gt 0) { "Controls: " + ($foundControls -join ", ") } else { "No UIA controls visible (window may be in tray)" }
@{ processFound = $true; pid = $p.Id; windows = $names; details = "Detected $($names.Count) window(s). $ctrlSummary" } | ConvertTo-Json -Compress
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
