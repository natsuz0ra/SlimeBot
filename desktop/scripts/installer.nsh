!include "MUI2.nsh"

!macro customHeader
  LangString DETAIL_WAITING_FOR_APP ${LANG_ENGLISH} 'Waiting for ${PRODUCT_NAME} to close.'
  LangString DETAIL_WAITING_FOR_APP ${LANG_SIMPCHINESE} '正在等待 ${PRODUCT_NAME} 关闭。'
  LangString ERROR_ELEVATION ${LANG_ENGLISH} "Unable to obtain administrator privileges (error $0)."
  LangString ERROR_ELEVATION ${LANG_SIMPCHINESE} "无法获取管理员权限（错误 $0）。"
  LangString ERROR_LOGON_SERVICE ${LANG_ENGLISH} "The Secondary Logon service is stopped."
  LangString ERROR_LOGON_SERVICE ${LANG_SIMPCHINESE} "辅助登录服务未运行。"

  !ifdef BUILD_UNINSTALLER
    ShowUninstDetails show
    LangString DETAIL_REMOVE_CLI_PATH ${LANG_ENGLISH} "Removing slimebot from the user PATH"
    LangString DETAIL_REMOVE_CLI_PATH ${LANG_SIMPCHINESE} "正在从用户 PATH 移除 slimebot"
    LangString ERROR_FILE_IN_USE ${LANG_ENGLISH} "Cannot remove a file that is in use: $R0"
    LangString ERROR_FILE_IN_USE ${LANG_SIMPCHINESE} "无法移除正在使用的文件：$R0"
  !else
    ShowInstDetails show
    LangString OPTIONS_TITLE ${LANG_ENGLISH} "Installation options"
    LangString OPTIONS_TITLE ${LANG_SIMPCHINESE} "安装选项"
    LangString OPTIONS_SUBTITLE ${LANG_ENGLISH} "Choose shortcuts and command-line access"
    LangString OPTIONS_SUBTITLE ${LANG_SIMPCHINESE} "选择快捷方式和命令行访问"
    LangString OPTIONS_DESCRIPTION ${LANG_ENGLISH} "Select the options you want to enable."
    LangString OPTIONS_DESCRIPTION ${LANG_SIMPCHINESE} "请选择要启用的选项。"
    LangString OPTIONS_DESKTOP_SHORTCUT ${LANG_ENGLISH} "Create a desktop shortcut"
    LangString OPTIONS_DESKTOP_SHORTCUT ${LANG_SIMPCHINESE} "创建桌面快捷方式"
    LangString OPTIONS_CLI_PATH ${LANG_ENGLISH} "Add the slimebot CLI to the user PATH"
    LangString OPTIONS_CLI_PATH ${LANG_SIMPCHINESE} "将 slimebot 命令行工具添加到用户 PATH"
    LangString DETAIL_ADD_CLI_PATH ${LANG_ENGLISH} "Adding slimebot to the user PATH"
    LangString DETAIL_ADD_CLI_PATH ${LANG_SIMPCHINESE} "正在将 slimebot 添加到用户 PATH"
    LangString DETAIL_PREPARING_INSTALLATION ${LANG_ENGLISH} "Preparing installation..."
    LangString DETAIL_PREPARING_INSTALLATION ${LANG_SIMPCHINESE} "正在准备安装…"
    LangString DETAIL_REMOVING_PREVIOUS_VERSION ${LANG_ENGLISH} "Removing previous version..."
    LangString DETAIL_REMOVING_PREVIOUS_VERSION ${LANG_SIMPCHINESE} "正在卸载旧版本…"
    LangString DETAIL_PREPARING_PACKAGE ${LANG_ENGLISH} "Preparing installation package..."
    LangString DETAIL_PREPARING_PACKAGE ${LANG_SIMPCHINESE} "正在准备安装包…"
    LangString DETAIL_EXTRACTING ${LANG_ENGLISH} "Extracting files: %s"
    LangString DETAIL_EXTRACTING ${LANG_SIMPCHINESE} "正在解压文件：%s"
    LangString DETAIL_COPYING_APPLICATION_FILES ${LANG_ENGLISH} "Copying application files..."
    LangString DETAIL_COPYING_APPLICATION_FILES ${LANG_SIMPCHINESE} "正在复制应用文件…"
    LangString DETAIL_INSTALLED_FILE ${LANG_ENGLISH} "Copied: $OUTDIR$0\$2"
    LangString DETAIL_INSTALLED_FILE ${LANG_SIMPCHINESE} "已复制：$OUTDIR$0\$2"
    LangString DETAIL_FINALIZING_INSTALLATION ${LANG_ENGLISH} "Creating shortcuts and registering application..."
    LangString DETAIL_FINALIZING_INSTALLATION ${LANG_SIMPCHINESE} "正在创建快捷方式并注册应用…"
    LangString ERROR_UNINSTALL_LAUNCH ${LANG_ENGLISH} "Could not start the previous version's uninstaller."
    LangString ERROR_UNINSTALL_LAUNCH ${LANG_SIMPCHINESE} "无法启动旧版本的卸载程序。"
  !endif
!macroend

!macro preInit
  StrCpy $LANGUAGE ${LANG_ENGLISH}
  !ifndef BUILD_UNINSTALLER
    ${If} ${UAC_IsInnerInstance}
      ; The outer installer has already shown the language selector.
      !insertmacro UAC_AsUser_GetGlobalVar $LANGUAGE
    ${EndIf}
  !endif
!macroend

!macro restoreInstallLanguage
  ReadRegDWORD $0 SHELL_CONTEXT "${INSTALL_REGISTRY_KEY}" InstallerLanguage
  ${If} $0 == ${LANG_ENGLISH}
  ${OrIf} $0 == ${LANG_SIMPCHINESE}
    StrCpy $LANGUAGE $0
  ${EndIf}
!macroend

!macro slimebotInstallStatus message
  ${IfNot} ${Silent}
    SetDetailsPrint both
    DetailPrint "${message}"
    ; The install section suppresses internal paths between stage messages.
    SetDetailsPrint lastused
  ${EndIf}
!macroend

!ifndef BUILD_UNINSTALLER
Var desktopShortcutChoice
Var desktopShortcutCheckbox
Var cliPathChoice
Var cliPathCheckbox

!macro customInit
  ; Fresh installs and older versions without saved choices default to both options enabled.
  StrCpy $desktopShortcutChoice 1
  StrCpy $cliPathChoice 1
  ClearErrors
  ReadRegDWORD $0 SHELL_CONTEXT "${INSTALL_REGISTRY_KEY}" CreateDesktopShortcut
  ${IfNot} ${Errors}
    ${If} $0 == 0
    ${OrIf} $0 == 1
      StrCpy $desktopShortcutChoice $0
    ${EndIf}
  ${EndIf}
  ClearErrors
  ReadRegDWORD $0 SHELL_CONTEXT "${INSTALL_REGISTRY_KEY}" AddCliToPath
  ${IfNot} ${Errors}
    ${If} $0 == 0
    ${OrIf} $0 == 1
      StrCpy $cliPathChoice $0
    ${EndIf}
  ${EndIf}
  ${If} ${Silent}
  ${OrIf} ${isUpdated}
    !insertmacro restoreInstallLanguage
  ${EndIf}
  ${If} ${isUpdated}
    SetAutoClose true
  ${EndIf}
  ClearErrors
!macroend

!macro customInstallMode
  ; Preserve the registry-backed install mode chosen by initMultiUser.
  ${If} ${isUpdated}
    ${If} $installMode == "all"
      StrCpy $isForceMachineInstall "1"
    ${Else}
      StrCpy $isForceCurrentInstall "1"
    ${EndIf}
  ${EndIf}
!macroend

!macro customPageAfterChangeDir
  Page custom desktopShortcutPageCreate desktopShortcutPageLeave

  ; Define the callback after electron-builder has registered its NSIS plug-ins.
  Function desktopShortcutPageCreate
    ${If} ${isUpdated}
      Abort
    ${EndIf}
    nsDialogs::Create 1018
    Pop $0
    ${if} $0 == error
      Abort
    ${endIf}

    !insertmacro MUI_HEADER_TEXT "$(OPTIONS_TITLE)" "$(OPTIONS_SUBTITLE)"
    ${NSD_CreateLabel} 0 0 100% 24u "$(OPTIONS_DESCRIPTION)"
    Pop $0
    ${NSD_CreateCheckbox} 0 32u 100% 18u "$(OPTIONS_DESKTOP_SHORTCUT)"
    Pop $desktopShortcutCheckbox
    ${if} $desktopShortcutChoice == 1
      ${NSD_Check} $desktopShortcutCheckbox
    ${endIf}
    ${NSD_CreateCheckbox} 0 54u 100% 18u "$(OPTIONS_CLI_PATH)"
    Pop $cliPathCheckbox
    ${if} $cliPathChoice == 1
      ${NSD_Check} $cliPathCheckbox
    ${endIf}
    nsDialogs::Show
  FunctionEnd

  Function desktopShortcutPageLeave
    ${NSD_GetState} $desktopShortcutCheckbox $desktopShortcutChoice
    ${NSD_GetState} $cliPathCheckbox $cliPathChoice
  FunctionEnd
!macroend

Function showCopiedFiles
  Exch $0
  Push $1
  Push $2
  FindFirst $1 $2 "$PLUGINSDIR\7z-out$0\*"
  ${DoWhile} $2 != ""
    ${If} $2 != "."
    ${AndIf} $2 != ".."
      ${If} ${FileExists} "$PLUGINSDIR\7z-out$0\$2\*.*"
        Push "$0\$2"
        Call showCopiedFiles
      ${Else}
        DetailPrint "$(DETAIL_INSTALLED_FILE)"
      ${EndIf}
    ${EndIf}
    FindNext $1 $2
  ${Loop}
  FindClose $1
  Pop $2
  Pop $1
  Pop $0
FunctionEnd

!macro slimebotExtract archive
  ${If} ${Silent}
    SetDetailsPrint none
    Nsis7z::Extract "${archive}"
  ${Else}
    SetDetailsPrint both
    Nsis7z::ExtractWithDetails "${archive}" "$(DETAIL_EXTRACTING)"
    SetDetailsPrint none
  ${EndIf}
!macroend

!macro slimebotCopyFiles
  !insertmacro slimebotInstallStatus "$(DETAIL_COPYING_APPLICATION_FILES)"
  ClearErrors
  CopyFiles /SILENT "$PLUGINSDIR\7z-out\*" "$OUTDIR"
  ${If} ${Errors}
    ; Preserve the result for electron-builder's retry logic.
    SetErrors
  ${ElseIfNot} ${Silent}
    SetDetailsPrint listonly
    Push ""
    Call showCopiedFiles
    ClearErrors
  ${EndIf}
  SetDetailsPrint none
!macroend

!macro customInstall
  WriteRegDWORD SHELL_CONTEXT "${INSTALL_REGISTRY_KEY}" InstallerLanguage $LANGUAGE
  WriteRegDWORD SHELL_CONTEXT "${INSTALL_REGISTRY_KEY}" CreateDesktopShortcut $desktopShortcutChoice
  WriteRegDWORD SHELL_CONTEXT "${INSTALL_REGISTRY_KEY}" AddCliToPath $cliPathChoice
  ${if} $desktopShortcutChoice == 0
    WinShell::UninstShortcut "$newDesktopLink"
    Delete "$newDesktopLink"
    ${if} $oldDesktopLink != $newDesktopLink
      WinShell::UninstShortcut "$oldDesktopLink"
      Delete "$oldDesktopLink"
    ${endIf}
  ${endIf}
  SetDetailsPrint both
  ${if} $cliPathChoice == 1
    DetailPrint "$(DETAIL_ADD_CLI_PATH)"
    System::Call 'Kernel32::SetEnvironmentVariable(t "SLIMEBOT_CLI_BIN", t "$INSTDIR\resources\bin")'
    nsExec::Exec `powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$target = $$env:SLIMEBOT_CLI_BIN.TrimEnd([char]92); $$cur = [Environment]::GetEnvironmentVariable('Path', [EnvironmentVariableTarget]::User); $$parts = @(); if ($$cur) { $$parts = $$cur -split ';' | Where-Object { $$_.Trim() -ne '' } }; if (-not ($$parts | Where-Object { $$_.Trim().TrimEnd([char]92).ToLowerInvariant() -eq $$target.ToLowerInvariant() })) { $$parts += $$target; [Environment]::SetEnvironmentVariable('Path', ($$parts -join ';'), [EnvironmentVariableTarget]::User) }"`
    Pop $0
  ${endIf}
!macroend

!else

!macro customUnInit
  !insertmacro restoreInstallLanguage
!macroend

!macro customUnInstall
  SetDetailsPrint both
  DetailPrint "$(DETAIL_REMOVE_CLI_PATH)"
  System::Call 'Kernel32::SetEnvironmentVariable(t "SLIMEBOT_CLI_BIN", t "$INSTDIR\resources\bin")'
  nsExec::Exec `powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$target = $$env:SLIMEBOT_CLI_BIN.TrimEnd([char]92).ToLowerInvariant(); $$cur = [Environment]::GetEnvironmentVariable('Path', [EnvironmentVariableTarget]::User); if ($$cur) { $$next = ($$cur -split ';' | Where-Object { $$_.Trim() -ne '' -and $$_.Trim().TrimEnd([char]92).ToLowerInvariant() -ne $$target }) -join ';'; if ($$next -ne $$cur) { [Environment]::SetEnvironmentVariable('Path', $$next, [EnvironmentVariableTarget]::User) } }"`
  Pop $0
!macroend

!endif
