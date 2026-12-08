!include "MUI2.nsh"

!ifndef APP_VERSION
  !define APP_VERSION "0.6.0"
!endif

!define APP_NAME "Outpost"
!define APP_PUBLISHER "angelolandingin-dev"
!define APP_EXE "Outpost.exe"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${APP_NAME}"

Name "${APP_NAME} ${APP_VERSION}"
OutFile "..\dist\Outpost-Setup-v${APP_VERSION}.exe"
InstallDir "$LOCALAPPDATA\${APP_NAME}"
InstallDirRegKey HKCU "${UNINST_KEY}" "InstallLocation"
RequestExecutionLevel user
SetCompressor /SOLID lzma

!define MUI_ICON "..\assets\outpost.ico"
!define MUI_UNICON "..\assets\outpost.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP_EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "Launch ${APP_NAME}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

Section "Install"
  SetOutPath "$INSTDIR"

  ; Gracefully close any running instance before replacing binary
  nsExec::ExecToStack 'taskkill /F /IM ${APP_EXE}'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM Outpost-windows-amd64.exe'
  Pop $0
  Pop $1
  nsExec::ExecToStack 'taskkill /F /IM om-receiver-windows-amd64.exe'
  Pop $0
  Pop $1

  File "/oname=${APP_EXE}" "..\dist\Outpost-windows-amd64.exe"
  File "..\assets\outpost.ico"

  ; Remove legacy pre-v0.9.0 Outpost history.db cache files (OMLog.db3 is now the sole DB)
  Delete "$APPDATA\om-receiver\history.db"
  Delete "$APPDATA\om-receiver\history.db-wal"
  Delete "$APPDATA\om-receiver\history.db-shm"
  Delete "$INSTDIR\history.db"
  Delete "$INSTDIR\history.db-wal"
  Delete "$INSTDIR\history.db-shm"

  ; Create Start Menu shortcut (indexes Outpost in Windows Search & Start)
  CreateDirectory "$SMPROGRAMS\${APP_NAME}"
  CreateShortCut "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\outpost.ico" 0
  CreateShortCut "$SMPROGRAMS\${APP_NAME}\Uninstall ${APP_NAME}.lnk" "$INSTDIR\Uninstall.exe" "" "$INSTDIR\outpost.ico" 0

  ; Create Desktop shortcut
  CreateShortCut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE}" "" "$INSTDIR\outpost.ico" 0

  ; Register in Windows Add/Remove Programs (Apps & Features)
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "${APP_PUBLISHER}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\${APP_EXE}"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  nsExec::ExecToStack 'taskkill /F /IM ${APP_EXE}'
  Pop $0
  Pop $1

  Delete "$DESKTOP\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\${APP_NAME}.lnk"
  Delete "$SMPROGRAMS\${APP_NAME}\Uninstall ${APP_NAME}.lnk"
  RMDir "$SMPROGRAMS\${APP_NAME}"

  Delete "$INSTDIR\${APP_EXE}"
  Delete "$INSTDIR\${APP_EXE}.old*"
  Delete "$INSTDIR\outpost.ico"
  Delete "$INSTDIR\Uninstall.exe"
  Delete "$APPDATA\om-receiver\history.db"
  Delete "$APPDATA\om-receiver\history.db-wal"
  Delete "$APPDATA\om-receiver\history.db-shm"
  RMDir "$INSTDIR"

  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "${APP_NAME}"
  DeleteRegKey HKCU "${UNINST_KEY}"
SectionEnd
