const assert = require('node:assert/strict')
const fs = require('node:fs')
const { createRequire } = require('node:module')
const { join } = require('node:path')
const { test } = require('node:test')
const { runInNewContext } = require('node:vm')

const scriptPath = join(__dirname, 'scripts', 'prepare-installer.cjs')
const script = fs.readFileSync(scriptPath, 'utf8')
const installer = fs.readFileSync(join(__dirname, 'scripts', 'installer.nsh'), 'utf8').replaceAll('\r\n', '\n')

function prepareTemplates() {
  const templateDir = join(__dirname, 'node_modules', 'app-builder-lib', 'templates', 'nsis')
  const files = new Map()
  const readFileSync = (path, encoding) => files.get(path) ?? fs.readFileSync(path, encoding)
  const patch = () => {
    const writes = []
    const writeFileSync = (path, source) => {
      writes.push(path)
      files.set(path, source)
    }
    const testRequire = Object.assign(
      name => name === 'node:fs' ? { readFileSync, writeFileSync } : require(name),
      { resolve: createRequire(scriptPath).resolve },
    )
    runInNewContext(script, { require: testRequire })
    return writes
  }

  patch()
  assert.deepEqual(patch(), [], 'the second run must leave all patched templates untouched')
  return name => readFileSync(join(templateDir, name), 'utf8').replaceAll('\r\n', '\n')
}

test('assisted Windows updates preserve choices and show only installation progress', () => {
  const template = prepareTemplates()
  assert.match(template('installer.nsi'), /\$\{AndIfNot\} \$\{Silent\}\s+\$\{AndIfNot\} \$\{isUpdated\}\s+!insertmacro MUI_LANGDLL_DISPLAY/)
  assert.match(installer, /\$\{OrIf\} \$\{isUpdated\}\s+!insertmacro restoreInstallLanguage/)
  assert.match(installer, /ReadRegDWORD \$0 SHELL_CONTEXT "[^"]+" InstallerLanguage/)
  assert.match(installer, /ReadRegDWORD \$0 SHELL_CONTEXT "[^"]+" CreateDesktopShortcut/)
  assert.match(installer, /ReadRegDWORD \$0 SHELL_CONTEXT "[^"]+" AddCliToPath/)
  assert.match(installer, /!macro customInstallMode\s+;[^\n]+\n\s+\$\{If\} \$\{isUpdated\}[\s\S]+\$isForceMachineInstall "1"[\s\S]+\$isForceCurrentInstall "1"/)
  assert.match(template('multiUserUi.nsh'), /!ifmacrodef customInstallMode\s+!insertmacro customInstallMode/)
  assert.match(template('assistedInstaller.nsh'), /skipPageIfUpdated\s+!insertmacro MUI_PAGE_DIRECTORY/)
  assert.match(template('assistedInstaller.nsh'), /\$\{AndIfNot\} \$\{isUpdated\}\s+StrCpy \$INSTDIR/)
  assert.match(installer, /Function desktopShortcutPageCreate\s+\$\{If\} \$\{isUpdated\}\s+Abort/)
  assert.match(template('assistedInstaller.nsh'), /!endif\s+!insertmacro MUI_PAGE_INSTFILES/)
  assert.match(installer, /ShowInstDetails show/)
  assert.match(installer, /Nsis7z::ExtractWithDetails/)
  assert.match(installer, /\$\{If\} \$\{isUpdated\}\s+SetAutoClose true/)
  assert.match(template('assistedInstaller.nsh'), /skipPageIfUpdated\s+!insertmacro MUI_PAGE_FINISH/)
  assert.match(template('installSection.nsh'), /\$\{orIf\} \$\{isUpdated\}\s+\$\{if\} \$\{isForceRun\}\s+!insertmacro doStartApp/)
})

test('installation stage messages have English and Simplified Chinese translations', () => {
  for (const [key, english, chinese] of [
    ['DETAIL_PREPARING_INSTALLATION', 'Preparing installation...', '正在准备安装…'],
    ['DETAIL_REMOVING_PREVIOUS_VERSION', 'Removing previous version...', '正在卸载旧版本…'],
    ['DETAIL_PREPARING_PACKAGE', 'Preparing installation package...', '正在准备安装包…'],
    ['DETAIL_EXTRACTING', 'Extracting files: %s', '正在解压文件：%s'],
    ['DETAIL_COPYING_APPLICATION_FILES', 'Copying application files...', '正在复制应用文件…'],
    ['DETAIL_FINALIZING_INSTALLATION', 'Creating shortcuts and registering application...', '正在创建快捷方式并注册应用…'],
  ]) {
    assert.ok(installer.includes(`LangString ${key} \${LANG_ENGLISH} "${english}"`), key)
    assert.ok(installer.includes(`LangString ${key} \${LANG_SIMPCHINESE} "${chinese}"`), key)
  }
})

test('installation status is interactive and updates before each stage', () => {
  const template = prepareTemplates()
  const installSection = template('installSection.nsh')
  const extractPackage = template('include/extractAppPackage.nsh')
  const installUtil = template('include/installUtil.nsh')
  const checkAppRunning = template('include/allowOnlyOneInstallerInstance.nsh')

  assert.match(installer, /!macro slimebotInstallStatus message\s+\$\{IfNot\} \$\{Silent\}\s+SetDetailsPrint both\s+DetailPrint "\$\{message\}"\s+;[^\n]+\n\s+SetDetailsPrint lastused\s+\$\{EndIf\}\s+!macroend/)
  assert.match(installSection, /\$\{IfNot\} \$\{Silent\}\s+SetDetailsPrint none\s+\$\{endif\}\s+!ifmacrodef slimebotInstallStatus\s+!insertmacro slimebotInstallStatus "\$\(DETAIL_PREPARING_INSTALLATION\)"\s+!endif\s+StrCpy \$appExe/)
  assert.match(checkAppRunning, /doStopProcess:\s+!ifmacrodef slimebotInstallStatus\s+!insertmacro slimebotInstallStatus "\$\(appClosing\)"\s+!else\s+DetailPrint "\$\(appClosing\)"\s+!endif/)
  assert.match(checkAppRunning, /!ifmacrodef slimebotInstallStatus\s+!insertmacro slimebotInstallStatus "\$\(DETAIL_WAITING_FOR_APP\)"[\s\S]*?Sleep 2000/)
  assert.match(installUtil, /Function uninstallOldVersion[\s\S]*?ClearErrors\s+Return\s+\$\{endif\}[\s\S]*?!ifmacrodef slimebotInstallStatus\s+!insertmacro slimebotInstallStatus "\$\(DETAIL_REMOVING_PREVIOUS_VERSION\)"\s+!endif\s+StrCpy \$uninstallerFileNameTemp/)
  assert.match(extractPackage, /!insertmacro identify_package\s+!ifmacrodef slimebotInstallStatus\s+!insertmacro slimebotInstallStatus "\$\(DETAIL_PREPARING_PACKAGE\)"\s+!endif\s+!insertmacro compute_files_for_current_arch/)
  assert.match(extractPackage, /!ifmacrodef slimebotExtract\s+!insertmacro slimebotExtract "\$\{FILE\}"\s+!else\s+Nsis7z::Extract "\$\{FILE\}"\s+!endif/)
  assert.match(installer, /!macro slimebotExtract archive\s+\$\{If\} \$\{Silent\}\s+SetDetailsPrint none\s+Nsis7z::Extract "\$\{archive\}"\s+\$\{Else\}\s+SetDetailsPrint both\s+Nsis7z::ExtractWithDetails "\$\{archive\}" "\$\(DETAIL_EXTRACTING\)"\s+SetDetailsPrint none\s+\$\{EndIf\}/)
  assert.match(extractPackage, /!ifmacrodef slimebotCopyFiles\s+!insertmacro slimebotCopyFiles\s+!else\s+CopyFiles \/SILENT/)
  assert.match(installer, /!macro slimebotCopyFiles\s+!insertmacro slimebotInstallStatus "\$\(DETAIL_COPYING_APPLICATION_FILES\)"\s+ClearErrors\s+CopyFiles \/SILENT "\$PLUGINSDIR\\7z-out\\\*" "\$OUTDIR"/)
  assert.match(installer, /\$\{ElseIfNot\} \$\{Silent\}\s+SetDetailsPrint listonly\s+Push ""\s+Call showCopiedFiles/)
  assert.match(installSection, /!insertmacro installApplicationFiles\s+!ifmacrodef slimebotInstallStatus\s+!insertmacro slimebotInstallStatus "\$\(DETAIL_FINALIZING_INSTALLATION\)"\s+!endif\s+!insertmacro registryAddInstallInfo\s+!insertmacro addStartMenuLink \$keepShortcuts\s+!insertmacro addDesktopLink \$keepShortcuts/)
})
