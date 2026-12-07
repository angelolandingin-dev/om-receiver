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
	"unsafe"
)

type SendRequest struct {
	TargetName string `json:"targetName"`
	TargetKey  string `json:"targetKey"`
	TargetType string `json:"targetType"` // "dm" or "room"
	Message    string `json:"message"`
	Mode       string `json:"mode"` // "chat", "buzz", "ack", "file", "status", "open"
	FilePath   string `json:"filePath"`
	StatusText string `json:"statusText"`
}

type ReactRequest struct {
	ChatKey   string `json:"chatKey"`
	MessageID string `json:"messageId"`
	Emoji     string `json:"emoji"` // empty string removes user's reaction
	Date      string `json:"date"`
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
	// OutputMessenger.exe is 32-bit (x86); matching 32-bit PowerShell avoids cross-bitness WinForms/COM issues.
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
try { [Console]::OutputEncoding = [System.Text.Encoding]::UTF8 } catch {}
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms

Add-Type @"
using System;
using System.Text;
using System.Reflection;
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
    [DllImport("user32.dll")] public static extern bool ScreenToClient(IntPtr hWnd, ref POINT lpPoint);
    [DllImport("user32.dll")] public static extern bool PostMessage(IntPtr hWnd, uint Msg, IntPtr wParam, IntPtr lParam);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern IntPtr SendMessage(IntPtr hWnd, uint Msg, IntPtr wParam, string lParam);
    [DllImport("user32.dll")] public static extern IntPtr SendMessage(IntPtr hWnd, uint Msg, IntPtr wParam, IntPtr lParam);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern uint RegisterWindowMessage(string lpString);
    [DllImport("user32.dll")] public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, IntPtr wParam, IntPtr lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);
    [DllImport("oleacc.dll")] public static extern int ObjectFromLresult(UIntPtr lResult, ref Guid riid, IntPtr wParam, [MarshalAs(UnmanagedType.IDispatch)] out object ppvObject);
    [DllImport("user32.dll")] public static extern int GetWindowLong(IntPtr hWnd, int nIndex);

    [StructLayout(LayoutKind.Sequential)]
    public struct RECT { public int Left, Top, Right, Bottom; }

    [StructLayout(LayoutKind.Sequential)]
    public struct POINT { public int X, Y; }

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

    public static List<IntPtr> FindIEControls(IntPtr parent) {
        var result = new List<IntPtr>();
        EnumChildWindows(parent, (hWnd, lParam) => {
            var sbCls = new StringBuilder(128);
            GetClassName(hWnd, sbCls, 128);
            if (sbCls.ToString() == "Internet Explorer_Server") {
                result.Add(hWnd);
            }
            return true;
        }, IntPtr.Zero);
        return result;
    }

    public static string HexEncodeEmoji(string emoji) {
        if (string.IsNullOrEmpty(emoji)) return "";
        string clean = emoji.Replace("\uFE0F", "");
        var sb = new StringBuilder();
        foreach (char ch in clean) {
            sb.Append("\\u");
            sb.Append(((int)ch).ToString("X4"));
        }
        return sb.ToString();
    }

    public static string TryInvokeReact(IntPtr ieHwnd, string chatKey, string msgId, string emoji, string msgDate) {
        try {
            uint msg = RegisterWindowMessage("WM_HTML_GETOBJECT");
            UIntPtr lRes;
            IntPtr sent = SendMessageTimeout(ieHwnd, msg, IntPtr.Zero, IntPtr.Zero, 2, 2000, out lRes);
            if (sent == IntPtr.Zero || lRes == UIntPtr.Zero) return "no-object";

            Guid iidDoc2 = new Guid("332C4425-26CB-11D0-B483-00C04FD90119");
            object docObj = null;
            int hr = ObjectFromLresult(lRes, ref iidDoc2, IntPtr.Zero, out docObj);
            if (hr != 0 || docObj == null) return "oleacc-hr:" + hr;

            object winObj = docObj.GetType().InvokeMember("parentWindow", BindingFlags.GetProperty, null, docObj, null);
            if (winObj == null) return "no-parentWindow";

            object extObj = winObj.GetType().InvokeMember("external", BindingFlags.GetProperty, null, winObj, null);
            if (extObj == null) return "no-external";

            string resolvedKey = chatKey;
            string resolvedTm = msgDate;
            string resolvedOtr = "0";

            // If the message element c_<msgId> is in the live _webChat DOM, read exact cb_<key>, tm, and otr attributes
            try {
                object par = docObj.GetType().InvokeMember("getElementById", BindingFlags.InvokeMethod, null, docObj, new object[] { "c_" + msgId });
                if (par != null) {
                    object tmVal = par.GetType().InvokeMember("getAttribute", BindingFlags.InvokeMethod, null, par, new object[] { "tm" });
                    if (tmVal != null && !string.IsNullOrEmpty(tmVal.ToString())) resolvedTm = tmVal.ToString();
                    object otrVal = par.GetType().InvokeMember("getAttribute", BindingFlags.InvokeMethod, null, par, new object[] { "otr" });
                    if (otrVal != null && !string.IsNullOrEmpty(otrVal.ToString())) resolvedOtr = otrVal.ToString();
                    object cur = par;
                    for (int depth = 0; depth < 12 && cur != null; depth++) {
                        object idObj = cur.GetType().InvokeMember("id", BindingFlags.GetProperty, null, cur, null);
                        string idStr = idObj != null ? idObj.ToString() : "";
                        if (idStr.StartsWith("cb_") && idStr.Length > 3) {
                            resolvedKey = idStr.Substring(3);
                            break;
                        }
                        cur = cur.GetType().InvokeMember("parentElement", BindingFlags.GetProperty, null, cur, null);
                    }
                }
            } catch {}

            string encodedEmoji = HexEncodeEmoji(emoji);
            extObj.GetType().InvokeMember("SendReactMessage", BindingFlags.InvokeMethod, null, extObj, new object[] {
                resolvedKey, msgId, encodedEmoji, resolvedTm, resolvedOtr
            });
            return "OK";
        } catch (Exception ex) {
            return "err:" + (ex.InnerException != null ? ex.InnerException.Message : ex.Message);
        }
    }

    public static string TryInvokeWebBuzz(IntPtr ieHwnd) {
        try {
            uint msg = RegisterWindowMessage("WM_HTML_GETOBJECT");
            UIntPtr lRes;
            IntPtr sent = SendMessageTimeout(ieHwnd, msg, IntPtr.Zero, IntPtr.Zero, 2, 2000, out lRes);
            if (sent == IntPtr.Zero || lRes == UIntPtr.Zero) return "no-object";

            Guid iidDoc2 = new Guid("332C4425-26CB-11D0-B483-00C04FD90119");
            object docObj = null;
            int hr = ObjectFromLresult(lRes, ref iidDoc2, IntPtr.Zero, out docObj);
            if (hr != 0 || docObj == null) return "oleacc-hr:" + hr;

            object winObj = docObj.GetType().InvokeMember("parentWindow", BindingFlags.GetProperty, null, docObj, null);
            if (winObj == null) return "no-parentWindow";

            string js = "try{var e=document.createEventObject();e.ctrlKey=true;e.keyCode=71;document.fireEvent('onkeypress',e);}catch(ex){}";
            winObj.GetType().InvokeMember("execScript", BindingFlags.InvokeMethod, null, winObj, new object[] { js, "JavaScript" });
            return "OK";
        } catch (Exception ex) {
            return "err:" + (ex.InnerException != null ? ex.InnerException.Message : ex.Message);
        }
    }

    public static string TryInvokeWebExternal(IntPtr ieHwnd, string methodName, object[] args) {
        try {
            uint msg = RegisterWindowMessage("WM_HTML_GETOBJECT");
            UIntPtr lRes;
            IntPtr sent = SendMessageTimeout(ieHwnd, msg, IntPtr.Zero, IntPtr.Zero, 2, 2000, out lRes);
            if (sent == IntPtr.Zero || lRes == UIntPtr.Zero) return "no-object";

            Guid iidDoc2 = new Guid("332C4425-26CB-11D0-B483-00C04FD90119"); // IID_IHTMLDocument2
            object docObj = null;
            int hr = ObjectFromLresult(lRes, ref iidDoc2, IntPtr.Zero, out docObj);
            if (hr != 0 || docObj == null) return "oleacc-hr:" + hr;

            object winObj = docObj.GetType().InvokeMember("parentWindow", BindingFlags.GetProperty, null, docObj, null);
            if (winObj == null) return "no-parentWindow";

            object extObj = winObj.GetType().InvokeMember("external", BindingFlags.GetProperty, null, winObj, null);
            if (extObj == null) return "no-external";

            extObj.GetType().InvokeMember(methodName, BindingFlags.InvokeMethod, null, extObj, args);
            return "OK";
        } catch (Exception ex) {
            return "err:" + (ex.InnerException != null ? ex.InnerException.Message : ex.Message);
        }
    }

    public static List<WinInfo> EnumAllChildren(IntPtr parent) {
        var result = new List<WinInfo>();
        EnumChildWindows(parent, (hWnd, lParam) => {
            var sbCls = new StringBuilder(128);
            GetClassName(hWnd, sbCls, 128);
            string cls = sbCls.ToString();
            if (cls == "Internet Explorer_Server" || cls == "Shell Embedding" || cls == "Shell DocObject View") {
                return true;
            }
            RECT r;
            GetWindowRect(hWnd, out r);
            int style = GetWindowLong(hWnd, -16);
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

    public static void SetEditText(IntPtr hWnd, string text) {
        SendMessage(hWnd, 0x000C, IntPtr.Zero, text ?? "");
    }

    public static void PasteHwnd(IntPtr hWnd) {
        SendMessage(hWnd, 0x0302, IntPtr.Zero, IntPtr.Zero);
    }

    public static void PostKey(IntPtr hWnd, int vk, int scanCode, bool extended) {
        uint downL = (uint)(1 | (scanCode << 16) | (extended ? (1 << 24) : 0));
        uint upL   = (uint)(1 | (scanCode << 16) | (extended ? (1 << 24) : 0) | (1u << 30) | (1u << 31));
        PostMessage(hWnd, 0x0100, (IntPtr)vk, unchecked((IntPtr)(int)downL));
        PostMessage(hWnd, 0x0101, (IntPtr)vk, unchecked((IntPtr)(int)upL));
    }

    public static void ClickHwndClient(IntPtr hWnd, int x, int y, bool doubleClick) {
        IntPtr lParam = (IntPtr)((y << 16) | (x & 0xFFFF));
        PostMessage(hWnd, 0x0201, (IntPtr)1, lParam);
        PostMessage(hWnd, 0x0202, IntPtr.Zero, lParam);
        if (doubleClick) {
            System.Threading.Thread.Sleep(45);
            PostMessage(hWnd, 0x0203, (IntPtr)1, lParam);
            PostMessage(hWnd, 0x0202, IntPtr.Zero, lParam);
        }
    }

    public static void ClickHwndCenter(IntPtr hWnd, bool doubleClick) {
        RECT r;
        GetClientRect(hWnd, out r);
        int x = Math.Max(1, (r.Right - r.Left) / 2);
        int y = Math.Max(1, (r.Bottom - r.Top) / 2);
        ClickHwndClient(hWnd, x, y, doubleClick);
    }

    public static void ClickHwndScreenPoint(IntPtr hWnd, int screenX, int screenY, bool doubleClick) {
        POINT pt = new POINT { X = screenX, Y = screenY };
        ScreenToClient(hWnd, ref pt);
        ClickHwndClient(hWnd, Math.Max(1, pt.X), Math.Max(1, pt.Y), doubleClick);
    }
}
"@

function Invoke-OMWebExternal([object[]]$topWins, [string]$methodName, [object[]]$methodArgs) {
    $errors = @()
    foreach ($w in $topWins) {
        $ies = [Win32Bridge]::FindIEControls($w.Hwnd)
        foreach ($ie in $ies) {
            $status = [Win32Bridge]::TryInvokeWebExternal($ie, $methodName, $methodArgs)
            if ($status -eq "OK") {
                return @{ ok = $true; window = $w.Title; detail = "OK" }
            }
            $errors += $status
        }
    }
    $errText = if ($errors.Count -gt 0) { ($errors | Select-Object -Unique) -join "; " } else { "no Internet Explorer_Server found" }
    return @{ ok = $false; window = ""; detail = $errText }
}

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

function Find-EditControls([IntPtr]$parentHwnd, [switch]$IncludeHidden) {
    $edits = @()
    $children = [Win32Bridge]::EnumAllChildren($parentHwnd)
    foreach ($c in $children) {
        if ($c.ClassName -match 'EDIT' -and $c.Enabled -and -not $c.ReadOnly) {
            if (-not $IncludeHidden -and (-not $c.Visible -or $c.Width -lt 40 -or $c.Height -lt 12)) { continue }
            $aid = Get-ControlAutoId $c.Hwnd
            $edits += [PSCustomObject]@{
                Info    = $c
                AutoId  = $aid
                Visible = $c.Visible
                Left    = $c.Left
                Top     = $c.Top
                Right   = $c.Right
                Bottom  = $c.Bottom
                Width   = $c.Width
                Height  = $c.Height
            }
        }
    }
    return $edits
}

function Pick-TxtSend($win) {
    $edits = @(Find-EditControls $win.Hwnd -IncludeHidden)
    foreach ($e in $edits) {
        if ($e.AutoId -eq "txtSend") { return $e.Info }
    }
    $vis = @($edits | Where-Object { $_.Visible -and $_.Width -ge 100 -and $_.AutoId -notin @("txtSearch", "txtPersonalmsg", "txtSearchLog", "txtCmdArgTooltip") })
    if ($vis.Count -gt 0) {
        return ($vis | Sort-Object Bottom, Width -Descending | Select-Object -First 1).Info
    }
    $any = @($edits | Where-Object { $_.AutoId -notin @("txtSearch", "txtPersonalmsg", "txtSearchLog", "txtCmdArgTooltip") })
    if ($any.Count -gt 0) {
        return ($any | Sort-Object Width, Bottom -Descending | Select-Object -First 1).Info
    }
    return $null
}

function Pick-TxtSearch($win) {
    $edits = @(Find-EditControls $win.Hwnd -IncludeHidden)
    foreach ($e in $edits) {
        if ($e.AutoId -eq "txtSearch") { return $e.Info }
    }
    $vis = @($edits | Where-Object { $_.Visible -and $_.AutoId -notin @("txtSend", "txtPersonalmsg", "txtSearchLog") -and $_.Top -le ($win.Top + 260) -and $_.Left -le ($win.Left + 420) })
    if ($vis.Count -gt 0) {
        return ($vis | Sort-Object Top | Select-Object -First 1).Info
    }
    return $null
}
`

const psReactBridgeScript = psWin32Helper + `
$ErrorActionPreference = 'Stop'

$chatKey = ($env:OM_CHAT_KEY + "").Trim()
$msgId   = ($env:OM_MSG_ID + "").Trim()
$emoji   = $env:OM_EMOJI
$msgDate = ($env:OM_MSG_DATE + "").Trim()

if (-not $chatKey -or -not $msgId) {
    @{ ok = $false; detail = "Missing chatKey or messageId for reaction." } | ConvertTo-Json -Compress
    exit 0
}

$procs = @(Get-Process -Name "OutputMessenger" -ErrorAction SilentlyContinue)
if ($procs.Count -eq 0) {
    @{ ok = $false; detail = "OutputMessenger.exe is not running." } | ConvertTo-Json -Compress
    exit 0
}
$pids = @($procs | ForEach-Object { $_.Id })
$topWins = [Win32Bridge]::FindTopWindows($pids)

$res = @{ ok = $false; window = ""; detail = "no Internet Explorer_Server found" }
$errs = @()
foreach ($w in $topWins) {
    $ies = [Win32Bridge]::FindIEControls($w.Hwnd)
    foreach ($ie in $ies) {
        $st = [Win32Bridge]::TryInvokeReact($ie, $chatKey, $msgId, $emoji, $msgDate)
        if ($st -eq "OK") {
            $res = @{ ok = $true; window = $w.Title; detail = "OK" }
            break
        }
        $errs += $st
    }
    if ($res.ok) { break }
}
if (-not $res.ok -and $errs.Count -gt 0) {
    $res.detail = ($errs | Select-Object -Unique) -join "; "
}
if ($res.ok) {
    $action = if ($emoji) { "Reacted $emoji" } else { "Removed reaction" }
    @{ ok = $true; detail = $action; window = $res.window; method = "web-external" } | ConvertTo-Json -Compress
    exit 0
}

@{ ok = $false; detail = "Could not invoke Output Messenger reaction handler ($($res.detail)). Open any chat tab once in Output Messenger so _webChat is initialized." } | ConvertTo-Json -Compress
`

const psSendBridgeScript = psWin32Helper + `
$ErrorActionPreference = 'Stop'

$target     = ($env:OM_TARGET + "").Trim()
$targetKey  = ($env:OM_TARGET_KEY + "").Trim()
$targetType = ($env:OM_TARGET_TYPE + "").Trim().ToLowerInvariant()
$mode       = ($env:OM_MODE + "").Trim().ToLowerInvariant()
$msgText    = $env:OM_MESSAGE
$filePath   = $env:OM_FILE
$statusText = ($env:OM_STATUS + "").Trim()

function Focus-Hwnd([IntPtr]$hwnd) {
    if ($hwnd -eq [IntPtr]::Zero) { return }
    if ([Win32Bridge]::IsIconic($hwnd)) {
        [void][Win32Bridge]::ShowWindow($hwnd, 9)
    } else {
        [void][Win32Bridge]::ShowWindow($hwnd, 5)
    }
    [void][Win32Bridge]::SetForegroundWindow($hwnd)
    Start-Sleep -Milliseconds 100
}

function Find-MainWin([object[]]$wins) {
    foreach ($w in $wins) {
        if (($w.Title + "").ToLowerInvariant() -like "*output messenger*") {
            return $w
        }
    }
    foreach ($w in $wins) {
        if ($w.Width -gt 200) { return $w }
    }
    if ($wins.Count -gt 0) { return $wins[0] }
    return $null
}

function Find-SeparateChatWin([object[]]$wins, [string]$name) {
    if ([string]::IsNullOrWhiteSpace($name)) { return $null }
    $needle = $name.Trim().ToLowerInvariant()
    foreach ($w in $wins) {
        $t = ($w.Title + "").Trim().ToLowerInvariant()
        if (-not $t -or $t -like "*output messenger*") { continue }
        if ($t -eq $needle -or $t.StartsWith($needle + " ") -or $t.StartsWith($needle + " -") -or $t.Contains($needle)) {
            return $w
        }
    }
    return $null
}

function Select-RowInFilterGridBackground([IntPtr]$gridHwnd, [string]$name) {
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
            [Win32Bridge]::ClickHwndScreenPoint($gridHwnd, $cx, $cy, $true)
            Start-Sleep -Milliseconds 300
            return $true
        }
    } catch {}
    return $false
}

function Open-ChatInBackground($mainWin, [string]$name) {
    if (-not $mainWin -or [string]::IsNullOrWhiteSpace($name)) { return $false }
    $map = Build-ControlMap $mainWin.Hwnd @("txtSearch", "lblSearch", "dgvFilterUsers", "lblCloseSearch")

    $searchCtrl = $map["txtSearch"]
    if ((-not $searchCtrl) -and $map.ContainsKey("lblSearch")) {
        [Win32Bridge]::ClickHwndCenter($map["lblSearch"].Hwnd, $false)
        Start-Sleep -Milliseconds 120
        $map = Build-ControlMap $mainWin.Hwnd @("txtSearch", "dgvFilterUsers", "lblCloseSearch")
        $searchCtrl = $map["txtSearch"]
    }
    if (-not $searchCtrl) {
        $searchCtrl = Pick-TxtSearch $mainWin
    }
    if (-not $searchCtrl) { return $false }

    [Win32Bridge]::SetEditText($searchCtrl.Hwnd, $name)
    Start-Sleep -Milliseconds 350

    $map = Build-ControlMap $mainWin.Hwnd @("dgvFilterUsers", "lblCloseSearch")
    $opened = $false
    if ($map.ContainsKey("dgvFilterUsers")) {
        $opened = Select-RowInFilterGridBackground $map["dgvFilterUsers"].Hwnd $name
    }
    if (-not $opened) {
        [Win32Bridge]::PostKey($searchCtrl.Hwnd, 0x28, 0x50, $true)
        Start-Sleep -Milliseconds 80
        [Win32Bridge]::PostKey($searchCtrl.Hwnd, 0x0D, 0x1C, $false)
        Start-Sleep -Milliseconds 300
    }

    if ($map.ContainsKey("lblCloseSearch")) {
        [Win32Bridge]::ClickHwndCenter($map["lblCloseSearch"].Hwnd, $false)
        Start-Sleep -Milliseconds 60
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
    @{ ok = $false; detail = "OutputMessenger.exe is running (PID $($pids[0])) but no WinForms window was found." } | ConvertTo-Json -Compress
    exit 0
}

if ($mode -eq "status") {
    $map = Build-ControlMap $mainWin.Hwnd @("txtPersonalmsg", "lblPersonalmsg")
    $pm = $map["txtPersonalmsg"]
    if ((-not $pm) -and $map.ContainsKey("lblPersonalmsg")) {
        [Win32Bridge]::ClickHwndCenter($map["lblPersonalmsg"].Hwnd, $false)
        Start-Sleep -Milliseconds 120
        $map = Build-ControlMap $mainWin.Hwnd @("txtPersonalmsg")
        $pm = $map["txtPersonalmsg"]
    }
    if (-not $pm) {
        @{ ok = $false; detail = "Could not locate txtPersonalmsg in Output Messenger." } | ConvertTo-Json -Compress
        exit 0
    }
    [Win32Bridge]::SetEditText($pm.Hwnd, $statusText)
    Start-Sleep -Milliseconds 60
    [Win32Bridge]::PostKey($pm.Hwnd, 0x0D, 0x1C, $false)
    Start-Sleep -Milliseconds 90
    @{ ok = $true; detail = "Updated personal status in background"; window = $mainWin.Title; method = "bg-txtPersonalmsg" } | ConvertTo-Json -Compress
    exit 0
}

$chatWin = Find-SeparateChatWin $topWins $target
$method = "bg-separate"

if (-not $chatWin) {
    if ($target) {
        [void](Open-ChatInBackground $mainWin $target)
        Start-Sleep -Milliseconds 180
        $topWins = [Win32Bridge]::FindTopWindows($pids)
        $chatWin = Find-SeparateChatWin $topWins $target
    }
    if ($chatWin) {
        $method = "bg-search-popup"
    } else {
        $chatWin = $mainWin
        $method = "bg-tabbed-main"
    }
}

if ($mode -eq "open") {
    Focus-Hwnd $chatWin.Hwnd
    @{ ok = $true; detail = "Opened chat in Output Messenger"; window = $chatWin.Title; method = $method } | ConvertTo-Json -Compress
    exit 0
}

$cMap = Build-ControlMap $chatWin.Hwnd @("txtSend", "picBuzz", "picMore", "picAcknowledgment")

if ($mode -eq "buzz") {
    if ($targetType -eq "room") {
        @{ ok = $false; detail = "Buzz is only supported in Direct Messages, not chat rooms." } | ConvertTo-Json -Compress
        exit 0
    }
    if (-not $cMap.ContainsKey("picBuzz") -and $cMap.ContainsKey("picMore")) {
        [Win32Bridge]::ClickHwndCenter($cMap["picMore"].Hwnd, $false)
        Start-Sleep -Milliseconds 180
        $cMap = Build-ControlMap $chatWin.Hwnd @("txtSend", "picBuzz", "picMore", "picAcknowledgment")
    }
    if ($cMap.ContainsKey("picBuzz")) {
        [Win32Bridge]::ClickHwndCenter($cMap["picBuzz"].Hwnd, $false)
        Start-Sleep -Milliseconds 100
        @{ ok = $true; detail = "Sent Buzz in background"; window = $chatWin.Title; method = "$method+picBuzz" } | ConvertTo-Json -Compress
        exit 0
    }
    # Fallback: trigger ChatMaster.WebChat_keypress Ctrl+G (keyCode 71) directly via _webChat DOM
    $buzzed = $false
    foreach ($w in $topWins) {
        $ies = [Win32Bridge]::FindIEControls($w.Hwnd)
        foreach ($ie in $ies) {
            if ([Win32Bridge]::TryInvokeWebBuzz($ie) -eq "OK") {
                $buzzed = $true
                break
            }
        }
        if ($buzzed) { break }
    }
    if ($buzzed) {
        Start-Sleep -Milliseconds 100
        @{ ok = $true; detail = "Sent Buzz in background"; window = $chatWin.Title; method = "$method+ctrl-g" } | ConvertTo-Json -Compress
        exit 0
    }
    @{ ok = $false; detail = "Could not trigger Buzz in Output Messenger (ensure a DM chat is open)." } | ConvertTo-Json -Compress
    exit 0
}

$sendCtrl = if ($cMap.ContainsKey("txtSend")) { $cMap["txtSend"] } else { Pick-TxtSend $chatWin }
if (-not $sendCtrl) {
    @{ ok = $false; detail = "Could not locate txtSend input box in '$($chatWin.Title)'." } | ConvertTo-Json -Compress
    exit 0
}

if ($mode -eq "ack" -and $cMap.ContainsKey("picAcknowledgment")) {
    [Win32Bridge]::ClickHwndCenter($cMap["picAcknowledgment"].Hwnd, $false)
    Start-Sleep -Milliseconds 80
}

if ($mode -eq "file") {
    if (-not (Test-Path -LiteralPath $filePath)) {
        @{ ok = $false; detail = "File not found: $filePath" } | ConvertTo-Json -Compress
        exit 0
    }
    $hadClip = $false
    $prevClip = $null
    try {
        if ([System.Windows.Forms.Clipboard]::ContainsText()) {
            $prevClip = [System.Windows.Forms.Clipboard]::GetText()
            $hadClip = $true
        }
        $files = New-Object System.Collections.Specialized.StringCollection
        [void]$files.Add($filePath)
        [System.Windows.Forms.Clipboard]::SetFileDropList($files)
        Start-Sleep -Milliseconds 60
        [Win32Bridge]::PasteHwnd($sendCtrl.Hwnd)
        Start-Sleep -Milliseconds 160
        [Win32Bridge]::PostKey($sendCtrl.Hwnd, 0x0D, 0x1C, $false)
        Start-Sleep -Milliseconds 80
    } finally {
        if ($hadClip -and $null -ne $prevClip) {
            try { [System.Windows.Forms.Clipboard]::SetText($prevClip) } catch {}
        }
    }
} else {
    [Win32Bridge]::SetEditText($sendCtrl.Hwnd, $msgText)
    Start-Sleep -Milliseconds 60
    [Win32Bridge]::PostKey($sendCtrl.Hwnd, 0x0D, 0x1C, $false)
    Start-Sleep -Milliseconds 90
}

@{ ok = $true; detail = "Sent silently via Output Messenger"; window = $chatWin.Title; method = $method } | ConvertTo-Json -Compress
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
$ieCount = 0
$wanted = @("txtSearch", "lblSearch", "dgvFilterUsers", "txtSend", "picBuzz", "picMore", "picAcknowledgment", "txtPersonalmsg")
foreach ($w in $topWins) {
    $t = ($w.Title + "").Trim()
    if ($w.Visible -or ($t.ToLowerInvariant() -like "*output messenger*")) {
        $ies = [Win32Bridge]::FindIEControls($w.Hwnd)
        $ieCount += $ies.Count
        $vState = if ($w.Visible) { "visible" } else { "tray/hidden" }
        $names += ("{0} [{1}, {2}x{3}, IE={4}]" -f $w.Title, $vState, $w.Width, $w.Height, $ies.Count)
        $map = Build-ControlMap $w.Hwnd $wanted
        foreach ($k in $wanted) {
            if ($map.ContainsKey($k)) {
                $cs = if ($map[$k].Visible) { "vis" } else { "hid" }
                $found += "$k($cs)"
            }
        }
        $edits = @(Find-EditControls $w.Hwnd -IncludeHidden)
        foreach ($e in $edits) {
            $editLines += ("  EDIT AutoId='{0}' vis={1} pos=({2},{3}) size={4}x{5}" -f $e.AutoId, $e.Visible, $e.Left, $e.Top, $e.Width, $e.Height)
        }
    }
}
$allLines = @($names) + @($editLines)
$arch = if ([IntPtr]::Size -eq 4) { "32-bit PS" } else { "64-bit PS" }
$summary = if ($found.Count -gt 0) { "Controls: " + (($found | Select-Object -Unique) -join ", ") } else { "No named AutoIds ($($editLines.Count) EDITs)" }
@{ processFound = $true; pid = $pids[0]; windows = $allLines; details = "[$arch] $($names.Count) window(s), $ieCount WebChat host(s). $summary" } | ConvertTo-Json -Compress
`

func sendViaOutputMessenger(req SendRequest) (SendResult, error) {
	if req.Mode == "" {
		req.Mode = "chat"
	}
	env := []string{
		"OM_TARGET=" + req.TargetName,
		"OM_TARGET_KEY=" + req.TargetKey,
		"OM_TARGET_TYPE=" + req.TargetType,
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

func reactViaOutputMessenger(req ReactRequest) (SendResult, error) {
	env := []string{
		"OM_CHAT_KEY=" + req.ChatKey,
		"OM_MSG_ID=" + req.MessageID,
		"OM_EMOJI=" + req.Emoji,
		"OM_MSG_DATE=" + req.Date,
	}

	raw, err := runHiddenPowerShell(psReactBridgeScript, env)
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

func openLocalFile(cleanPath string) error {
	shell32 := syscall.NewLazyDLL("shell32.dll")
	shellExec := shell32.NewProc("ShellExecuteW")
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := syscall.UTF16PtrFromString(cleanPath)
	if err != nil {
		return err
	}
	dir, err := syscall.UTF16PtrFromString(filepath.Dir(cleanPath))
	if err != nil {
		return err
	}
	r, _, _ := shellExec.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0,
		uintptr(unsafe.Pointer(dir)),
		1, // SW_SHOWNORMAL
	)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW failed with code %d for %s", r, cleanPath)
	}
	return nil
}

func revealLocalFile(cleanPath string) error {
	if _, err := os.Stat(cleanPath); err == nil {
		cmd := exec.Command("explorer.exe")
		// Pass /select, outside quotes so explorer.exe parses paths containing spaces properly.
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CmdLine: fmt.Sprintf(`explorer.exe /select,"%s"`, cleanPath),
		}
		return cmd.Start()
	}
	dir := filepath.Dir(cleanPath)
	if _, err := os.Stat(dir); err == nil {
		cmd := exec.Command("explorer.exe")
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CmdLine: fmt.Sprintf(`explorer.exe "%s"`, dir),
		}
		return cmd.Start()
	}
	return fmt.Errorf("file not found on disk: %s", cleanPath)
}
