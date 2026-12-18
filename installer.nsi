; Yousj Launcher installer (NSIS, per-user install, no admin needed)
Unicode True
!include "MUI2.nsh"
!include "LogicLib.nsh"

Name "Yousj Launcher"
OutFile "YousjLauncher-Setup-v1.0.8.exe"
InstallDir "$LOCALAPPDATA\Programs\Yousj Launcher"
InstallDirRegKey HKCU "Software\Yousj Launcher" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma
BrandingText "Yousj Launcher v1.0.8"
VIProductVersion "1.0.8.0"
VIAddVersionKey "ProductName" "Yousj Launcher"
VIAddVersionKey "FileDescription" "Yousj Launcher Setup"
VIAddVersionKey "FileVersion" "1.0.8.0"
VIAddVersionKey "CompanyName" "Yousj"

!define MUI_ICON "src/app.ico"
!define MUI_UNICON "src/app.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\YousjLauncher.exe"
!define MUI_FINISHPAGE_RUN_TEXT "立即运行 Yousj Launcher"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH

!insertmacro MUI_LANGUAGE "SimpChinese"

Section "Yousj Launcher 主程序" SecMain
  SectionIn RO
  SetOutPath "$INSTDIR"
  File "dist/YousjLauncher.exe"
  File "/oname=使用说明.txt" "dist/readme.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "Software\Yousj Launcher" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher" "DisplayName" "Yousj Launcher"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher" "DisplayVersion" "1.0.8"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher" "Publisher" "Yousj"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher" "DisplayIcon" "$INSTDIR\YousjLauncher.exe,0"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher" "InstallLocation" "$INSTDIR"
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher" "NoModify" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher" "NoRepair" 1
SectionEnd

Section "在桌面创建快捷方式" SecDesktop
  CreateShortcut "$DESKTOP\Yousj Launcher.lnk" "$INSTDIR\YousjLauncher.exe" "" "$INSTDIR\YousjLauncher.exe" 0
SectionEnd

Section "开始菜单快捷方式" SecStartMenu
  CreateDirectory "$SMPROGRAMS\Yousj Launcher"
  CreateShortcut "$SMPROGRAMS\Yousj Launcher\Yousj Launcher.lnk" "$INSTDIR\YousjLauncher.exe" "" "$INSTDIR\YousjLauncher.exe" 0
  CreateShortcut "$SMPROGRAMS\Yousj Launcher\卸载 Yousj Launcher.lnk" "$INSTDIR\Uninstall.exe"
SectionEnd

LangString DESC_SecMain ${LANG_SIMPCHINESE} "启动器主程序（必装）"
LangString DESC_SecDesktop ${LANG_SIMPCHINESE} "在桌面创建「Yousj Launcher」快捷方式，打勾才创建"
LangString DESC_SecStartMenu ${LANG_SIMPCHINESE} "在开始菜单创建 Yousj Launcher 和卸载项"
!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecMain} $(DESC_SecMain)
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} $(DESC_SecDesktop)
  !insertmacro MUI_DESCRIPTION_TEXT ${SecStartMenu} $(DESC_SecStartMenu)
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Section "Uninstall"
  Delete "$DESKTOP\Yousj Launcher.lnk"
  Delete "$SMPROGRAMS\Yousj Launcher\Yousj Launcher.lnk"
  Delete "$SMPROGRAMS\Yousj Launcher\卸载 Yousj Launcher.lnk"
  RMDir "$SMPROGRAMS\Yousj Launcher"
  Delete "$INSTDIR\YousjLauncher.exe"
  Delete "$INSTDIR\使用说明.txt"
  Delete "$INSTDIR\Uninstall.exe"
  ; Keep YousjData (accounts/saves/mods) unless the folder is empty.
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\YousjLauncher"
  DeleteRegKey HKCU "Software\Yousj Launcher"
SectionEnd
