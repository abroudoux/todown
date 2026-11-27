Unicode true

####
## Installer of todown for Windows: todown-setup.exe.
##
## Built by `wails3 task package:windows` (desktop/Taskfile.yml), which runs:
##   makensis -DARG_WAILS_AMD64_BINARY=<todown-desktop.exe> -DARG_TODOWN_HOST=<todown.exe>
##            -DARG_NOTICES=<THIRD_PARTY_NOTICES.txt> -DINFO_PRODUCTVERSION=<x.y.z> project.nsi
##
## It installs, for the current user only (no administrator rights, no UAC
## prompt), in %LOCALAPPDATA%\Programs\todown:
##   - todown-desktop.exe, the app;
##   - todown.exe, the host it starts (it must sit next to the app);
##   - THIRD_PARTY_NOTICES.txt.
## WebView2 is installed when missing (bootstrapper from
## `wails3 generate webview2bootstrapper`, needs the network).
####

!define INFO_PROJECTNAME    "todown"
!define INFO_COMPANYNAME    "todown"
!define INFO_PRODUCTNAME    "todown"
!define INFO_COPYRIGHT      "© todown"
!ifndef INFO_PRODUCTVERSION
    !define INFO_PRODUCTVERSION "0.0.0"
!endif
!define PRODUCT_EXECUTABLE  "todown-desktop.exe"
!define UNINST_KEY_NAME     "todown"
!define WAILS_INSTALL_SCOPE "user"
!define WAILS_INSTALL_WEBVIEW_DETAILPRINT "Installation de WebView2 (Microsoft Edge)"
!define WAILS_WIN10_REQUIRED "todown demande Windows 10 ou plus récent."
!define WAILS_ARCHITECTURE_NOT_SUPPORTED "todown ne s'installe pas sur ce type de processeur (il demande un PC x64)."

!ifndef ARG_TODOWN_HOST
    !error "ARG_TODOWN_HOST (todown.exe) manquant"
!endif
!ifndef ARG_NOTICES
    !error "ARG_NOTICES (THIRD_PARTY_NOTICES.txt) manquant"
!endif

!include "wails_tools.nsh"

# The version information must have four parts.
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "Installation de ${INFO_PRODUCTNAME}"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# HiDPI. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true

!include "MUI.nsh"

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\${PRODUCT_EXECUTABLE}"
!define MUI_FINISHPAGE_RUN_TEXT "Ouvrir todown"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "French"

Name "${INFO_PRODUCTNAME}"
OutFile "..\..\bin\todown-setup.exe"
InstallDir "$LOCALAPPDATA\Programs\${INFO_PRODUCTNAME}"
ShowInstDetails show

# Stops the app and its host when they run from the install folder, so their
# files can be replaced or removed. The host is stopped mid-download: the
# downloads resume at the next launch.
!macro todown.stopRunning
    DetailPrint "Arrêt de todown s'il est ouvert"
    nsExec::Exec `powershell -NoProfile -NonInteractive -Command "Get-Process todown,todown-desktop -ErrorAction SilentlyContinue | Where-Object { $$_.Path -like '$INSTDIR\*' } | Stop-Process -Force"`
    Pop $0
    Sleep 500
!macroend

Function .onInit
    !insertmacro wails.checkArchitecture
FunctionEnd

Section
    !insertmacro wails.setShellContext

    !insertmacro wails.webview2runtime

    SetOutPath $INSTDIR
    !insertmacro todown.stopRunning

    !insertmacro wails.files
    File "/oname=todown.exe" "${ARG_TODOWN_HOST}"
    File "/oname=THIRD_PARTY_NOTICES.txt" "${ARG_NOTICES}"

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"

    !insertmacro wails.writeUninstaller
SectionEnd

Section "uninstall"
    !insertmacro wails.setShellContext

    !insertmacro todown.stopRunning

    # « Lancer au démarrage de la session » (Wails autostart: value named
    # after the app in HKCU\...\Run).
    DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "todown"

    # WebView2 data of the app. The settings, the tools and the films are
    # kept (see docs/installation.md to remove them).
    RMDir /r "$AppData\${PRODUCT_EXECUTABLE}"

    Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"
    Delete "$INSTDIR\todown.exe"
    Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.deleteUninstaller
    RMDir $INSTDIR
SectionEnd
