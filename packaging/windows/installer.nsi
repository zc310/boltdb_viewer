Unicode true
!include "MUI2.nsh"
!include "x64.nsh"
!include "LogicLib.nsh"

Name "BoltDB Viewer"
OutFile "${OUTPUT}"
InstallDir "$LOCALAPPDATA\Programs\boltdb-viewer"
InstallDirRegKey HKCU "Software\zc310\boltdb-viewer" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma
!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\boltdb_viewer.exe"
!define MUI_FINISHPAGE_RUN_NOTCHECKED
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "${LICENSE}"
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "SimpChinese"

Function .onInit
!if "${ARCH}" == "arm64"
  ${IfNot} ${IsNativeARM64}
    MessageBox MB_ICONSTOP "This installer requires Windows ARM64."
    Abort
  ${EndIf}
!else
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "This installer requires 64-bit Windows."
    Abort
  ${EndIf}
!endif
FunctionEnd

Section "Install"
  SetShellVarContext current
  SetOutPath "$INSTDIR"
  File /oname=boltdb_viewer.exe "${BINARY}"
  File /oname=icon.ico "${ICON}"
  File /oname=README.md "${README}"
  File /oname=LICENSE "${LICENSE}"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateDirectory "$SMPROGRAMS\BoltDB Viewer"
  CreateShortcut "$SMPROGRAMS\BoltDB Viewer\BoltDB Viewer.lnk" "$INSTDIR\boltdb_viewer.exe" "" "$INSTDIR\icon.ico"
  CreateShortcut "$SMPROGRAMS\BoltDB Viewer\Uninstall.lnk" "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "Software\zc310\boltdb-viewer" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "DisplayName" "BoltDB Viewer"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "Publisher" "zc310"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "URLInfoAbout" "https://github.com/zc310/boltdb_viewer"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "DisplayIcon" "$INSTDIR\icon.ico"
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "NoModify" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer" "NoRepair" 1
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  SetOutPath "$TEMP"
  Delete "$INSTDIR\boltdb_viewer.exe"
  Delete "$INSTDIR\icon.ico"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\Uninstall.exe"
  Delete "$SMPROGRAMS\BoltDB Viewer\BoltDB Viewer.lnk"
  Delete "$SMPROGRAMS\BoltDB Viewer\Uninstall.lnk"
  RMDir "$SMPROGRAMS\BoltDB Viewer"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "Software\zc310\boltdb-viewer"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\boltdb-viewer"
SectionEnd
