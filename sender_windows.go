//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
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
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Window string `json:"window"`
	Method string `json:"method"`
}

type BridgeDiagnostics struct {
	ProcessFound bool     `json:"processFound"`
	PID          int      `json:"pid"`
	Windows      []string `json:"windows"`
	Details      string   `json:"details"`
}

func resolvePowerShellExe() string {
	// OutputMessenger.exe is 32-bit (x86); matching 32-bit PowerShell avoids cross-bitness WinForms UIA issues.
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	wow := filepath.Join(sysRoot, "SysWOW64", "WindowsPowerShell", "v1.0", "powershell.exe")
	if _, err := os.Stat(wow); err == nil {
		return wow
	}
	return "powershell.exe"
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

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		resolvePowerShellExe(),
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

	err = cmd.Run()
	outStr := strings.TrimSpace(stdout.String())
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("Output Messenger bridge timed out after 12s")
	}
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

const psWin32Helper = `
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
    [DllImport("user32.dll")] public static extern bool IsWindowEnabled(IntPtr hWnd);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumWindowsProc lpEnumFunc, IntPtr lParam);
    [DllImport("user32.dll")] public static extern bool EnumChildWindows(IntPtr hWndParent, EnumWindowsProc lpEnumFunc, IntPtr lParam);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint lpdwProcessId);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr hWnd, StringBuilder lpString, int nMaxCount);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr hWnd, StringBuilder lpClassName, int nMaxCount);
    [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr hWnd, out RECT lpRect);
    [DllImport("user32.dll")] public static extern bool GetClientRect(IntPtr hWnd, out RECT lpRect);
    [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr hWnd, uint Msg, IntPtr wParam, IntPtr lParam);
    [DllImport("user32.dll")] public static extern int GetWindowLong(IntPtr hWnd, int nIndex);
    [DllImport("user32.dll")] public static extern bool SetCursorPos(int X, int Y);
    [DllImport("user32.dll")] public static extern void mouse_event(uint dwFlags, uint dx, uint dy, uint dwData, UIntPtr dwExtraInfo);

    [StructLayout(LayoutKind.Sequential)]
    public struct RECT { public int Left, Top, Right, Bottom; }

    public class WinInfo {
        public IntPtr Hwnd;
        public string ClassName;
        public string Title;
        public bool Visible;
        public bool Enabled;
        public bool ReadOnly;
        public int Left, Top, Right, Bottom;
        public int Width { get { return Right - Left; } }
        public int Height { get { return Bottom - Top; } }
    }

    public static List<WinInfo> FindTopWindows(int[] pids) {
        var pidSet = new HashSet<uint>();
        foreach (int p in pids) pidSet.Add((uint)p);
        var result = new List<WinInfo>();
        EnumWindows((hWnd, lParam) => {
            uint pid;
            GetWindowThreadProcessId(hWnd, out pid);
            if (pidSet.Contains(pid)) {
                var sbCls = new StringBuilder(128);
                GetClassName(hWnd, sbCls, 128);
                string cls = sbCls.ToString();
                if (cls.StartsWith("WindowsForms10.Window")) {
                    var sbT = new StringBuilder(256);
                    GetWindowText(hWnd, sbT, 256);
                    RECT r;
                    GetWindowRect(hWnd, out r);
                    result.Add(new WinInfo {
                        Hwnd = hWnd, ClassName = cls, Title = sbT.ToString(),
                        Visible = IsWindowVisible(hWnd), Enabled = IsWindowEnabled(hWnd),
                        Left = r.Left, Top = r.Top, Right = r.Right, Bottom = r.Bottom
                    });
                }
            }
            return true;
        }, IntPtr.Zero);
        return result;
    }

    public static List<WinInfo> EnumAllChildren(IntPtr parent) {
        var result = new List<WinInfo>();
        EnumChildWindows(parent, (hWnd, lParam) => {
            var sbCls = new StringBuilder(128);
            GetClassName(hWnd, sbCls, 128);
            string cls = sbCls.ToString();
            // Skip embedded IE WebBrowser hosts completely to prevent COM/UIA hangs
            if (cls == "Internet Explorer_Server" || cls == "Shell Embedding" || cls == "Shell DocObject View") {
                return true;
            }
            RECT r;
            GetWindowRect(hWnd, out r);
            int style = GetWindowLong(hWnd, -16); // GWL_STYLE
            bool isReadOnly = (cls.IndexOf("EDIT", StringComparison.OrdinalIgnoreCase) >= 0) && ((style & 0x0800) != 0);
            result.Add(new WinInfo {
                Hwnd = hWnd, ClassName = cls, Title = "",
                Visible = IsWindowVisible(hWnd), Enabled = IsWindowEnabled(hWnd),
                ReadOnly = isReadOnly,
                Left = r.Left, Top = r.Top, Right = r.Right, Bottom = r.Bottom
            });
            return true;
        }, IntPtr.Zero);
        return result;
    }

    public static void ClickHwndCenter(IntPtr hWnd) {
        RECT r;
        GetClientRect(hWnd, out r);
        int x = Math.Max(1, (r.Right - r.Left) / 2);
        int y = Math.Max(1, (r.Bottom - r.Top) / 2);
        IntPtr lParam = (IntPtr)((y << 16) | (x & 0xFFFF));
        PostMessage(hWnd, 0x0201, (IntPtr)1, lParam);
        PostMessage(hWnd, 0x0202, IntPtr.Zero, lParam);
    }

    public static void ClickScreen(int x, int y, bool doubleClick) {
        SetCursorPos(x, y);
        mouse_event(0x0002, 0, 0, 0, UIntPtr.Zero);
        mouse_event(0x0004, 0, 0, 0, UIntPtr.Zero);
        if (doubleClick) {
            System.Threading.Thread.Sleep(55);
            mouse_event(0x0002, 0, 0, 0, UIntPtr.Zero);
            mouse_event(0x0004, 0, 0, 0, UIntPtr.Zero);
        }
    }
}
"@

function Get-ControlAutoId([IntPtr]$hwnd) {
    try {
        $el = [System.Windows.Automation.AutomationElement]::FromHandle($hwnd)
        if ($el) { return ($el.Current.AutomationId + "").Trim() }
    } catch {}
    return ""
}

function Build-ControlMap([IntPtr]$parentHwnd, [string[]]$wantedIds) {
    $map = @{}
    $wanted = @{}
    foreach ($id in $wantedIds) { $wanted[$id] = $true }
    $children = [Win32Bridge]::EnumAllChildren($parentHwnd)
    foreach ($c in $children) {
        $aid = Get-ControlAutoId $c.Hwnd
        if ($aid -and $wanted.ContainsKey($aid)) {
            if (-not $map.ContainsKey($aid) -or ($c.Visible -and $c.Enabled -and -not $map[$aid].Visible)) {
                $map[$aid] = $c
            }
        }
    }
    return $map
}

function Find-EditControls([IntPtr]$parentHwnd) {
    $edits = @()
    $children = [Win32Bridge]::EnumAllChildren($parentHwnd)
    foreach ($c in $children) {
        if ($c.ClassName -match 'EDIT' -and $c.Visible -and $c.Enabled -and -not $c.ReadOnly -and $c.Width -ge 40 -and $c.Height -ge 12) {
            $aid = Get-ControlAutoId $c.Hwnd
            $edits += [PSCustomObject]@{
                Info   = $c
                AutoId = $aid
                Left   = $c.Left
                Top    = $c.Top
                Right  = $c.Right
                Bottom = $c.Bottom
                Width  = $c.Width
                Height = $c.Height
            }
        }
    }
    return $edits
}

function Pick-TxtSend($win) {
    $edits = @(Find-EditControls $win.Hwnd)
    foreach ($e in $edits) {
        if ($e.AutoId -eq "txtSend") { return $e.Info }
    }
    # Geometric fallback: lowest wide editable box (skipping top-left search/status boxes)
    $candidates = @($edits | Where-Object {
        $_.AutoId -notin @("txtSearch", "txtPersonalmsg", "txtSearchLog", "txtCmdArgTooltip") -and
        $_.Width -ge 100 -and
        $_.Bottom -ge ($win.Top + [int]($win.Height * 0.45))
    })
    if ($candidates.Count -eq 0) {
        $candidates = @($edits | Where-Object { $_.AutoId -notin @("txtSearch", "txtPersonalmsg", "txtSearchLog") })
    }
    if ($candidates.Count -gt 0) {
        return ($candidates | Sort-Object Bottom, Width -Descending | Select-Object -First 1).Info
    }
    return $null
}

function Pick-TxtSearch($win) {
    $edits = @(Find-EditControls $win.Hwnd)
    foreach ($e in $edits) {
        if ($e.AutoId -eq "txtSearch") { return $e.Info }
    }
    # Geometric fallback: top-left sidebar edit box
    $candidates = @($edits | Where-Object {
        $_.AutoId -notin @("txtSend", "txtPersonalmsg", "txtSearchLog") -and
        $_.Top -le ($win.Top + 260) -and
        $_.Left -le ($win.Left + 420)
    })
    if ($candidates.Count -gt 0) {
        return ($candidates | Sort-Object Top | Select-Object -First 1).Info
    }
    return $null
}
`

const psSendBridgeScript = psWin32Helper + `
$ErrorActionPreference = 'Stop'

$target     = ($env:OM_TARGET + "").Trim()
$mode       = ($env:OM_MODE + "").Trim().ToLowerInvariant()
$msgText    = $env:OM_MESSAGE
$filePath   = $env:OM_FILE
$statusText = ($env:OM_STATUS + "").Trim()
$callerPid  = [int]$env:OM_CALLER_PID

function Focus-Hwnd([IntPtr]$hwnd) {
    if ($hwnd -eq [IntPtr]::Zero) { return }
    if ([Win32Bridge]::IsIconic($hwnd)) {
        [void][Win32Bridge]::ShowWindow($hwnd, 9)
    } else {
        [void][Win32Bridge]::ShowWindow($hwnd, 5)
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

function Focus-EditCtrl($ctrl) {
    try {
        $el = [System.Windows.Automation.AutomationElement]::FromHandle($ctrl.Hwnd)
        if ($el) { $el.SetFocus(); return }
    } catch {}
    $cx = [int]($ctrl.Left + ($ctrl.Width / 2))
    $cy = [int]($ctrl.Top + ($ctrl.Height / 2))
    [Win32Bridge]::ClickScreen($cx, $cy, $false)
}

function Find-MainWin([object[]]$wins) {
    foreach ($w in $wins) {
        if (($w.Title + "").ToLowerInvariant() -like "*output messenger*" -and $w.Width -gt 200) {
            return $w
        }
    }
    foreach ($w in $wins) {
        if ($w.Visible -and $w.Width -gt 200) { return $w }
    }
    if ($wins.Count -gt 0) { return $wins[0] }
    return $null
}

function Find-SeparateChatWin([object[]]$wins, [string]$name) {
    if ([string]::IsNullOrWhiteSpace($name)) { return $null }
    $needle = $name.Trim().ToLowerInvariant()
    foreach ($w in $wins) {
        if (-not $w.Visible) { continue }
        $t = ($w.Title + "").Trim().ToLowerInvariant()
        if ($t -like "*output messenger*") { continue }
        if ($t -eq $needle -or $t.StartsWith($needle + " ") -or $t.StartsWith($needle + " -") -or $t.Contains($needle)) {
            return $w
        }
    }
    return $null
}

function Select-RowInFilterGrid([IntPtr]$gridHwnd, [string]$name) {
    try {
        $gridEl = [System.Windows.Automation.AutomationElement]::FromHandle($gridHwnd)
        if (-not $gridEl) { return $false }
        $needle = $name.Trim().ToLowerInvariant()
        $rows = $gridEl.FindAll([System.Windows.Automation.TreeScope]::Children, [System.Windows.Automation.Condition]::TrueCondition)
        $exactRow = $null
        $partialRow = $null
        $checked = 0
        foreach ($row in $rows) {
            if ($checked -ge 25) { break }
            $checked++
            try {
                if ($row.Current.IsOffscreen) { continue }
                $rect = $row.Current.BoundingRectangle
                if ($rect.Width -lt 20 -or $rect.Height -lt 12) { continue }
                $textParts = @()
                $rn = ($row.Current.Name + "").Trim()
                if ($rn) { $textParts += $rn }
                $cells = $row.FindAll([System.Windows.Automation.TreeScope]::Children, [System.Windows.Automation.Condition]::TrueCondition)
                foreach ($cell in $cells) {
                    $vp = $null
                    if ($cell.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
                        $v = ($vp.Current.Value + "").Trim()
                        if ($v -and $v -ne "(null)") { $textParts += $v }
                    }
                    $cn = ($cell.Current.Name + "").Trim()
                    if ($cn) { $textParts += $cn }
                }
                $txt = ($textParts -join " ").Trim().ToLowerInvariant()
                if (-not $txt) { continue }
                if ($txt -match '^(users|chat rooms|departments|custom groups|ai chats|messages|recent)(\s*\(\d+\))?$') { continue }
                if ($txt -eq $needle -or $txt -match ("(^|\s)" + [regex]::Escape($needle) + "(\s|$)")) {
                    $exactRow = $row
                    break
                }
                if (-not $partialRow -and $txt.Contains($needle)) {
                    $partialRow = $row
                }
            } catch {}
        }
        $match = if ($exactRow) { $exactRow } else { $partialRow }
        if ($match) {
            $r = $match.Current.BoundingRectangle
            $cx = [int]($r.Left + ($r.Width / 2))
            $cy = [int]($r.Top + ($r.Height / 2))
            [Win32Bridge]::ClickScreen($cx, $cy, $true)
            Start-Sleep -Milliseconds 320
            return $true
        }
    } catch {}
    return $false
}

function Open-ChatViaMainSearch($mainWin, [string]$name) {
    if (-not $mainWin -or [string]::IsNullOrWhiteSpace($name)) { return $false }
    Focus-Hwnd $mainWin.Hwnd
    $map = Build-ControlMap $mainWin.Hwnd @("txtSearch", "lblSearch", "dgvFilterUsers", "lblCloseSearch")

    $searchCtrl = $map["txtSearch"]
    if ((-not $searchCtrl -or -not $searchCtrl.Visible) -and $map.ContainsKey("lblSearch")) {
        [Win32Bridge]::ClickHwndCenter($map["lblSearch"].Hwnd)
        Start-Sleep -Milliseconds 140
        $map = Build-ControlMap $mainWin.Hwnd @("txtSearch", "dgvFilterUsers", "lblCloseSearch")
        $searchCtrl = $map["txtSearch"]
    }
    if (-not $searchCtrl) {
        $searchCtrl = Pick-TxtSearch $mainWin
    }
    if (-not $searchCtrl) { return $false }

    Focus-EditCtrl $searchCtrl
    Start-Sleep -Milliseconds 70
    [System.Windows.Forms.SendKeys]::SendWait("^a")
    [System.Windows.Forms.Clipboard]::SetText($name)
    Start-Sleep -Milliseconds 40
    [System.Windows.Forms.SendKeys]::SendWait("^v")
    Start-Sleep -Milliseconds 380

    $map = Build-ControlMap $mainWin.Hwnd @("dgvFilterUsers", "lblCloseSearch")
    $opened = $false
    if ($map.ContainsKey("dgvFilterUsers") -and $map["dgvFilterUsers"].Visible) {
        $opened = Select-RowInFilterGrid $map["dgvFilterUsers"].Hwnd $name
    }
    if (-not $opened) {
        [System.Windows.Forms.SendKeys]::SendWait("{DOWN}{ENTER}")
        Start-Sleep -Milliseconds 350
    }

    if ($map.ContainsKey("lblCloseSearch") -and $map["lblCloseSearch"].Visible) {
        [Win32Bridge]::ClickHwndCenter($map["lblCloseSearch"].Hwnd)
        Start-Sleep -Milliseconds 80
    }
    return $true
}

$procs = @(Get-Process -Name "OutputMessenger" -ErrorAction SilentlyContinue)
if ($procs.Count -eq 0) {
    @{ ok = $false; detail = "OutputMessenger.exe is not running. Launch and log into Output Messenger first." } | ConvertTo-Json -Compress
    exit 0
}
$pids = @($procs | ForEach-Object { $_.Id })
$topWins = [Win32Bridge]::FindTopWindows($pids)
$mainWin = Find-MainWin $topWins

if (-not $mainWin) {
    Restore-Caller
    @{ ok = $false; detail = "OutputMessenger.exe is running (PID $($pids[0])) but no WinForms window was found." } | ConvertTo-Json -Compress
    exit 0
}

if (-not $mainWin.Visible) {
    Focus-Hwnd $mainWin.Hwnd
    Start-Sleep -Milliseconds 220
    $topWins = [Win32Bridge]::FindTopWindows($pids)
    $mainWin = Find-MainWin $topWins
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
    if ($mode -eq "status") {
        Focus-Hwnd $mainWin.Hwnd
        $map = Build-ControlMap $mainWin.Hwnd @("txtPersonalmsg", "lblPersonalmsg")
        $pm = $map["txtPersonalmsg"]
        if ((-not $pm -or -not $pm.Visible) -and $map.ContainsKey("lblPersonalmsg")) {
            [Win32Bridge]::ClickHwndCenter($map["lblPersonalmsg"].Hwnd)
            Start-Sleep -Milliseconds 140
            $map = Build-ControlMap $mainWin.Hwnd @("txtPersonalmsg")
            $pm = $map["txtPersonalmsg"]
        }
        if (-not $pm) {
            @{ ok = $false; detail = "Could not locate txtPersonalmsg in Output Messenger." } | ConvertTo-Json -Compress
            exit 0
        }
        Focus-EditCtrl $pm
        Start-Sleep -Milliseconds 70
        [System.Windows.Forms.SendKeys]::SendWait("^a")
        [System.Windows.Forms.Clipboard]::SetText($statusText)
        Start-Sleep -Milliseconds 40
        [System.Windows.Forms.SendKeys]::SendWait("^v")
        Start-Sleep -Milliseconds 60
        [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
        Start-Sleep -Milliseconds 100
        @{ ok = $true; detail = "Updated personal status in Output Messenger"; window = $mainWin.Title; method = "txtPersonalmsg" } | ConvertTo-Json -Compress
        exit 0
    }

    $chatWin = Find-SeparateChatWin $topWins $target
    $method = "separate-window"

    if (-not $chatWin) {
        if ($target) {
            [void](Open-ChatViaMainSearch $mainWin $target)
            Start-Sleep -Milliseconds 200
            $topWins = [Win32Bridge]::FindTopWindows($pids)
            $chatWin = Find-SeparateChatWin $topWins $target
        }
        if ($chatWin) {
            $method = "search-popup"
        } else {
            $chatWin = $mainWin
            $method = "tabbed-main"
        }
    }

    if ($mode -eq "open") {
        Focus-Hwnd $chatWin.Hwnd
        @{ ok = $true; detail = "Opened chat in Output Messenger"; window = $chatWin.Title; method = $method } | ConvertTo-Json -Compress
        exit 0
    }

    Focus-Hwnd $chatWin.Hwnd
    $cMap = Build-ControlMap $chatWin.Hwnd @("txtSend", "picBuzz", "picAcknowledgment")

    if ($mode -eq "buzz") {
        if (-not $cMap.ContainsKey("picBuzz")) {
            @{ ok = $false; detail = "Could not locate picBuzz button in Output Messenger." } | ConvertTo-Json -Compress
            exit 0
        }
        [Win32Bridge]::ClickHwndCenter($cMap["picBuzz"].Hwnd)
        Start-Sleep -Milliseconds 120
        @{ ok = $true; detail = "Sent Buzz via Output Messenger"; window = $chatWin.Title; method = "$method+picBuzz" } | ConvertTo-Json -Compress
        exit 0
    }

    $sendCtrl = if ($cMap.ContainsKey("txtSend")) { $cMap["txtSend"] } else { Pick-TxtSend $chatWin }
    if (-not $sendCtrl) {
        @{ ok = $false; detail = "Could not locate txtSend input box in '$($chatWin.Title)'." } | ConvertTo-Json -Compress
        exit 0
    }

    if ($mode -eq "ack" -and $cMap.ContainsKey("picAcknowledgment")) {
        [Win32Bridge]::ClickHwndCenter($cMap["picAcknowledgment"].Hwnd)
        Start-Sleep -Milliseconds 100
    }

    Focus-EditCtrl $sendCtrl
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

    @{ ok = $true; detail = "Sent via Output Messenger"; window = $chatWin.Title; method = $method } | ConvertTo-Json -Compress
} finally {
    if ($hadClip -and $null -ne $prevClip) {
        try { [System.Windows.Forms.Clipboard]::SetText($prevClip) } catch {}
    }
    if ($mode -ne "open") {
        Restore-Caller
    }
}
`

const psDiagnoseScript = psWin32Helper + `
$ErrorActionPreference = 'SilentlyContinue'
$procs = @(Get-Process -Name "OutputMessenger")
if ($procs.Count -eq 0) {
    @{ processFound = $false; pid = 0; windows = @(); details = "OutputMessenger.exe is not running" } | ConvertTo-Json -Compress
    exit 0
}
$pids = @($procs | ForEach-Object { $_.Id })
$topWins = [Win32Bridge]::FindTopWindows($pids)
$names = @()
$found = @()
$editLines = @()
$wanted = @("txtSearch", "lblSearch", "dgvFilterUsers", "txtSend", "picBuzz", "picAcknowledgment", "txtPersonalmsg")
foreach ($w in $topWins) {
    if ($w.Visible) {
        $names += ("{0} [visible, {1}x{2}]" -f $w.Title, $w.Width, $w.Height)
        $map = Build-ControlMap $w.Hwnd $wanted
        foreach ($k in $wanted) {
            if ($map.ContainsKey($k)) {
                $cs = if ($map[$k].Visible) { "vis" } else { "hid" }
                $found += "$k($cs)"
            }
        }
        $edits = @(Find-EditControls $w.Hwnd)
        foreach ($e in $edits) {
            $editLines += ("  EDIT AutoId='{0}' pos=({1},{2}) size={3}x{4}" -f $e.AutoId, $e.Left, $e.Top, $e.Width, $e.Height)
        }
    }
}
$allLines = @($names) + @($editLines)
$arch = if ([IntPtr]::Size -eq 4) { "32-bit PS" } else { "64-bit PS" }
$summary = if ($found.Count -gt 0) { "Controls: " + (($found | Select-Object -Unique) -join ", ") } else { "No named AutoIds ($($editLines.Count) visible EDITs)" }
@{ processFound = $true; pid = $pids[0]; windows = $allLines; details = "[$arch] $($names.Count) visible window(s). $summary" } | ConvertTo-Json -Compress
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
