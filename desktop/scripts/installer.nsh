!include "MUI2.nsh"

!macro customHeader
  !ifdef BUILD_UNINSTALLER
    ShowUninstDetails show
  !else
    ShowInstDetails show
  !endif
!macroend

!ifndef BUILD_UNINSTALLER
Var desktopShortcutChoice
Var desktopShortcutCheckbox
Var cliPathChoice
Var cliPathCheckbox

!macro customInit
  ; Silent installs and upgrades retain desktop shortcut and CLI PATH registration by default.
  StrCpy $desktopShortcutChoice 1
  StrCpy $cliPathChoice 1
!macroend

!macro customPageAfterChangeDir
  Page custom desktopShortcutPageCreate desktopShortcutPageLeave
  !define MUI_PAGE_CUSTOMFUNCTION_SHOW installFilesPageShow
!macroend

Function desktopShortcutPageCreate
  nsDialogs::Create 1018
  Pop $0
  ${if} $0 == error
    Abort
  ${endIf}

  !insertmacro MUI_HEADER_TEXT "安装选项 / Install options" "选择快捷方式与命令行工具 / Choose shortcuts and CLI"
  ${NSD_CreateLabel} 0 0 100% 24u "开始安装前，可选择创建桌面快捷方式以及注册 slimebot 命令行工具。$\r$\nChoose whether to create a desktop shortcut and register the slimebot CLI."
  Pop $0
  ${NSD_CreateCheckbox} 0 32u 100% 18u "创建桌面快捷方式 / Create desktop shortcut"
  Pop $desktopShortcutCheckbox
  ${if} $desktopShortcutChoice == 1
    ${NSD_Check} $desktopShortcutCheckbox
  ${endIf}
  ${NSD_CreateCheckbox} 0 54u 100% 18u "注册 slimebot 命令行工具到用户 PATH / Add slimebot CLI to user PATH"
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

Function installFilesPageShow
  SetDetailsPrint both
  DetailPrint "正在准备 SlimeBot 程序文件 / Preparing SlimeBot application files"
FunctionEnd

!macro customInstall
  SetDetailsPrint both
  DetailPrint "程序文件已复制到 $INSTDIR / Application files copied"
  ${if} $desktopShortcutChoice == 0
    DetailPrint "未选择桌面快捷方式，正在移除 / Removing unselected desktop shortcut"
    WinShell::UninstShortcut "$newDesktopLink"
    Delete "$newDesktopLink"
    ${if} $oldDesktopLink != $newDesktopLink
      WinShell::UninstShortcut "$oldDesktopLink"
      Delete "$oldDesktopLink"
    ${endIf}
  ${else}
    DetailPrint "桌面快捷方式已处理 / Desktop shortcut ready"
  ${endIf}
  ${if} $cliPathChoice == 1
    DetailPrint "正在注册 slimebot CLI 到用户 PATH / Registering slimebot CLI in user PATH"
    System::Call 'Kernel32::SetEnvironmentVariable(t "SLIMEBOT_CLI_BIN", t "$INSTDIR\resources\bin")'
    nsExec::ExecToLog 'powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$target = $$env:SLIMEBOT_CLI_BIN.TrimEnd([char]92); $$cur = [Environment]::GetEnvironmentVariable([string]''Path'', [EnvironmentVariableTarget]::User); $$parts = @(); if ($$cur) { $$parts = $$cur -split '';'' | Where-Object { $$_.Trim() -ne '''' } }; if (-not ($$parts | Where-Object { $$_.Trim().TrimEnd([char]92).ToLowerInvariant() -eq $$target.ToLowerInvariant() })) { $$parts += $$target; [Environment]::SetEnvironmentVariable([string]''Path'', ($$parts -join '';''), [EnvironmentVariableTarget]::User) }"'
    Pop $0
  ${else}
    DetailPrint "已跳过 slimebot CLI PATH 注册 / Skipped slimebot CLI PATH registration"
  ${endIf}
  DetailPrint "安装完成 / Installation complete"
!macroend

!endif

!macro customUnInstall
  SetDetailsPrint both
  DetailPrint "正在卸载 SlimeBot / Uninstalling SlimeBot"
  DetailPrint "正在移除用户 PATH 中的 slimebot CLI / Removing slimebot CLI from user PATH"
  System::Call 'Kernel32::SetEnvironmentVariable(t "SLIMEBOT_CLI_BIN", t "$INSTDIR\resources\bin")'
  nsExec::ExecToLog 'powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$target = $$env:SLIMEBOT_CLI_BIN.TrimEnd([char]92).ToLowerInvariant(); $$cur = [Environment]::GetEnvironmentVariable([string]''Path'', [EnvironmentVariableTarget]::User); if ($$cur) { $$next = ($$cur -split '';'' | Where-Object { $$_.Trim() -ne '''' -and $$_.Trim().TrimEnd([char]92).ToLowerInvariant() -ne $$target }) -join '';''; if ($$next -ne $$cur) { [Environment]::SetEnvironmentVariable([string]''Path'', $$next, [EnvironmentVariableTarget]::User) } }"'
  Pop $0
  DetailPrint "正在移除 $INSTDIR 中的程序文件 / Removing application files"
!macroend
