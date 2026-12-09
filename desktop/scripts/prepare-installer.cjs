const fs = require('node:fs')
const path = require('node:path')

const templates = path.join(path.dirname(require.resolve('app-builder-lib/package.json')), 'templates', 'nsis')
const patchedTemplates = new Map()

function patchTemplate(relativePath, replacements, normalize = source => source) {
  const file = path.join(templates, relativePath)
  const original = fs.readFileSync(file, 'utf8')
  let source = normalize(original.replaceAll('\r\n', '\n'))
  for (const [before, after] of replacements) {
    if (source.includes(after)) continue
    if (!source.includes(before)) {
      throw new Error(`Unsupported electron-builder NSIS template: ${relativePath}\nExpected: ${before}`)
    }
    source = source.replaceAll(before, after)
  }
  if (original.includes('\r\n')) source = source.replaceAll('\n', '\r\n')
  if (source !== original) patchedTemplates.set(file, source)
}

function withSilentDefault(messageBox) {
  return [messageBox, `${messageBox} /SD IDOK`]
}

// Shared templates also run without the custom include in portable builds.
function withCustomMacro(indent, original, name, call) {
  return [
    `${indent}!ifmacrodef ${name}`,
    ...call.map(line => `${indent}  ${line}`),
    ...(original ? [`${indent}!else`, `${indent}  ${original}`] : []),
    `${indent}!endif`,
  ].join('\n')
}

function installStatus(indent, message, fallback) {
  return withCustomMacro(indent, fallback, 'slimebotInstallStatus', [`!insertmacro slimebotInstallStatus "$(${message})"`])
}

function prependInstallStatus(indent, instruction, message) {
  const before = `${indent}${instruction}`
  return [before, `${installStatus(indent, message)}\n${before}`]
}

const languageSelector = [
  '  !ifdef DISPLAY_LANG_SELECTOR',
  '    !ifndef BUILD_UNINSTALLER',
  '      ${IfNot} ${UAC_IsInnerInstance}',
  '        !insertmacro MUI_LANGDLL_DISPLAY',
  '      ${EndIf}',
  '    !endif',
  '  !endif',
].join('\n')
const silentGuardedLanguageSelector = languageSelector.replace(
  '        !insertmacro MUI_LANGDLL_DISPLAY',
  '      ${AndIfNot} ${Silent}\n        !insertmacro MUI_LANGDLL_DISPLAY',
)
const updateGuardedLanguageSelector = silentGuardedLanguageSelector.replace(
  '      ${AndIfNot} ${Silent}',
  '      ${AndIfNot} ${Silent}\n      ${AndIfNot} ${isUpdated}',
)

patchTemplate('installer.nsi', [
  ['  !ifdef DISPLAY_LANG_SELECTOR\n    !insertmacro MUI_LANGDLL_DISPLAY\n  !endif', updateGuardedLanguageSelector],
  ['"Unable to elevate, error $0"', '"$(ERROR_ELEVATION)"'],
  withSilentDefault('MessageBox mb_IconStop|mb_TopMost|mb_SetForeground "$(ERROR_ELEVATION)"'),
], source => source.replace(silentGuardedLanguageSelector, updateGuardedLanguageSelector)
  .replace(languageSelector, updateGuardedLanguageSelector))

patchTemplate('common.nsh', [
  withSilentDefault('MessageBox MB_OK "$(win7Required)"'),
  withSilentDefault('MessageBox MB_OK|MB_ICONEXCLAMATION "$(x64WinRequired)"'),
])

patchTemplate('multiUserUi.nsh', [
  ['!ifmacrodef customInstallmode', '!ifmacrodef customInstallMode'],
  ['"Unable to elevate, error $0"', '"$(ERROR_ELEVATION)"'],
  ['"Logon service not running, aborting!"', '"$(ERROR_LOGON_SERVICE)"'],
])

patchTemplate('assistedInstaller.nsh', [
  ['      ${If} $0 == ""', '      ${If} $0 == ""\n      ${AndIfNot} ${isUpdated}'],
  ['    !insertmacro MUI_PAGE_FINISH', '    !insertmacro skipPageIfUpdated\n    !insertmacro MUI_PAGE_FINISH'],
])

patchTemplate('installSection.nsh', [
  prependInstallStatus('', 'StrCpy $appExe', 'DETAIL_PREPARING_INSTALLATION'),
  prependInstallStatus('', '!insertmacro registryAddInstallInfo', 'DETAIL_FINALIZING_INSTALLATION'),
  [
    [
      '# for assisted installer run only if silent, because assisted installer has run after finish option',
      '  ${if} ${isForceRun}',
      '  ${andIf} ${Silent}',
      '    !insertmacro doStartApp',
      '  ${endIf}',
    ].join('\n'),
    [
      '# The assisted installer skips the Finish page on updates.',
      '  ${if} ${Silent}',
      '  ${orIf} ${isUpdated}',
      '    ${if} ${isForceRun}',
      '      !insertmacro doStartApp',
      '    ${endIf}',
      '  ${endIf}',
    ].join('\n'),
  ],
], source => source
  .replace('  SetDetailsPrint both\n${endif}\n', '  SetDetailsPrint none\n${endif}\n')
  .replace('SetDetailsPrint none\n\nVar /GLOBAL keepShortcuts', 'Var /GLOBAL keepShortcuts'))

const extract = 'Nsis7z::Extract "${FILE}"'
const copy = 'CopyFiles /SILENT "$PLUGINSDIR\\7z-out\\*" $OUTDIR'
const copyFailed = 'DetailPrint `Can\'t modify "${PRODUCT_NAME}"\'s files.`'
const unpackCall = ['!insertmacro slimebotExtract "${FILE}"']
const stagedExtract = '  SetOutPath "$PLUGINSDIR\\7z-out"\n'
const directExtract = '    RMDir /r "$PLUGINSDIR\\7z-out"\n\n'
const stagedExtractMacro = withCustomMacro('  ', extract, 'slimebotExtract', unpackCall)
const directExtractMacro = withCustomMacro('    ', extract, 'slimebotExtract', unpackCall)

patchTemplate('include/extractAppPackage.nsh', [
  prependInstallStatus('  ', '!insertmacro compute_files_for_current_arch', 'DETAIL_PREPARING_PACKAGE'),
  [`${stagedExtract}  ${extract}\n`, `${stagedExtract}${stagedExtractMacro}\n`],
  [`${directExtract}    ${extract}\n`, `${directExtract}${directExtractMacro}\n`],
  [`\n    ${copy}\n`, `\n${withCustomMacro('    ', copy, 'slimebotCopyFiles', ['!insertmacro slimebotCopyFiles'])}\n`],
  [`    ${copyFailed}`, `    !ifmacrondef slimebotCopyFiles\n      ${copyFailed}\n    !endif`],
  withSilentDefault('MessageBox MB_OK|MB_ICONEXCLAMATION "$(decompressionFailed)$\\n$R0"'),
], source => source
  .replaceAll('Nsis7z::ExtractWithDetails "${FILE}" "正在解压 / Extracting %s"', extract)
  .replaceAll('    DetailPrint "正在复制文件到 $OUTDIR / Copying files to $OUTDIR"\n', ''))

const appClosing = 'DetailPrint "$(appClosing)"'
const waitingForApp = 'DetailPrint `Waiting for "${PRODUCT_NAME}" to close.`'
patchTemplate('include/allowOnlyOneInstallerInstance.nsh', [
  [`      ${appClosing}`, installStatus('      ', 'appClosing', appClosing)],
  [`            ${waitingForApp}`, installStatus('            ', 'DETAIL_WAITING_FOR_APP', waitingForApp)],
], source => source.replace('DetailPrint "$(DETAIL_WAITING_FOR_APP)"', waitingForApp))

patchTemplate('include/installUtil.nsh', [
  prependInstallStatus('  ', 'StrCpy $uninstallerFileNameTemp', 'DETAIL_REMOVING_PREVIOUS_VERSION'),
  [
    '  IfErrors 0 +3\n  DetailPrint `Uninstall was not successful. Not able to launch uninstaller!`\n  Return',
    [
      '  ${If} ${Errors}',
      '    SetDetailsPrint both',
      '    DetailPrint "$(ERROR_UNINSTALL_LAUNCH)"',
      '    SetDetailsPrint none',
      '    Return',
      '  ${EndIf}',
    ].join('\n'),
  ],
  withSilentDefault('MessageBox MB_OK|MB_ICONEXCLAMATION "$(uninstallFailed): $R0"'),
], source => source.replace(
  '\n    DetailPrint `Uninstall was not successful. Uninstaller error code: $R0.`\n    SetErrorLevel 2',
  '\n    SetErrorLevel 2',
))

patchTemplate('uninstaller.nsh', [
  ['      CreateDirectory "$PLUGINSDIR\\old-install"', '      SetDetailsPrint none\n      CreateDirectory "$PLUGINSDIR\\old-install"'],
  ['        DetailPrint "File is busy, aborting: $R0"', '        SetDetailsPrint both\n        DetailPrint "$(ERROR_FILE_IN_USE)"\n        SetDetailsPrint none'],
  ['        Abort `Can\'t rename "$INSTDIR" to "$PLUGINSDIR\\old-install".`', '        SetDetailsPrint both\n        Abort "$(ERROR_FILE_IN_USE)"'],
  ['    SetOutPath $TEMP', '    SetDetailsPrint none\n    SetOutPath $TEMP\n    SetDetailsPrint both'],
])

patchTemplate('messages.yml', [
  ['decompressionFailed:\n', 'decompressionFailed:\n  zh_CN: 解压文件失败，请重新运行安装程序。\n'],
  ['uninstallFailed:\n', 'uninstallFailed:\n  zh_CN: 无法卸载旧版本，请重新运行安装程序。\n'],
  ['appClosing:\n', 'appClosing:\n  zh_CN: 正在关闭 ${PRODUCT_NAME}…\n'],
])

for (const [file, source] of patchedTemplates) fs.writeFileSync(file, source)
