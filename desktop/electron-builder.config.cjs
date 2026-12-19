const path = require('node:path')

const windows = process.platform === 'win32'

module.exports = {
  appId: 'com.natsuzora.slimebot.desktop',
  productName: 'SlimeBot',
  extraMetadata: {
    slimebotAutoUpdate: process.platform === 'win32' || process.platform === 'darwin',
    slimebotSigned: Boolean(process.env.CSC_LINK),
  },
  directories: { output: 'dist' },
  files: ['main.cjs', 'preload.cjs', 'host-client.cjs', 'browser.cjs', 'browser-automation.cjs', 'browser-bridge.cjs',
    'mac-cli.cjs', 'mac-updater.cjs',
    'speech.cjs', 'speech-audio.cjs', 'speech-catalog.json', 'speech-engine.cjs', 'speech-models.cjs', 'speech-worker.cjs',
    'backend-diagnostics.cjs', 'package.json', 'resources/icon.png', 'resources/tray.png', 'resources/trayTemplate.png', 'resources/trayTemplate@2x.png', 'resources/tray-*.png'],
  asarUnpack: ['speech-worker.cjs', 'speech-audio.cjs', 'node_modules/transcribe-cpp/**', 'node_modules/@transcribe-cpp/**',
    'node_modules/koffi/**', 'node_modules/@koromix/**'],
  extraResources: [
    {
      from: path.join('build', windows ? 'slimebot.exe' : 'slimebot'),
      to: path.join('bin', windows ? 'slimebot.exe' : 'slimebot'),
    },
    {
      from: path.join('build', windows ? 'slimebot-cli.cmd' : 'slimebot-cli'),
      to: path.join('bin', windows ? 'slimebot-cli.cmd' : 'slimebot-cli'),
    },
    { from: 'build/cli', to: 'cli' },
    { from: '../web/dist', to: 'renderer' },
    { from: 'build/vendor', to: 'bin/vendor' },
    { from: '../THIRD_PARTY_NOTICES.md', to: 'THIRD_PARTY_NOTICES.md' },
    { from: '../frontend/node_modules/@fontsource-variable/geist/LICENSE', to: 'licenses/Geist.txt' },
    { from: '../frontend/node_modules/@fontsource-variable/jetbrains-mono/LICENSE', to: 'licenses/JetBrains-Mono.txt' },
  ],
  asar: true,
  // Run on the final universal bundle, after merging architectures and setting Electron fuses.
  afterSign: require('./scripts/sign-mac-adhoc.cjs'),
  mac: {
    ...(process.env.CSC_LINK ? {} : { identity: null }),
    entitlements: 'resources/entitlements.mac.plist',
    entitlementsInherit: 'resources/entitlements.mac.plist',
    category: 'public.app-category.productivity',
    icon: 'resources/icon.icns',
    artifactName: 'SlimeBot-${version}-macos-${arch}.${ext}',
    hardenedRuntime: true,
    extendInfo: {
      NSDesktopFolderUsageDescription: 'Allow SlimeBot to access Desktop files for tasks you request, including through messaging platforms.',
      NSDocumentsFolderUsageDescription: 'Allow SlimeBot to access Documents for tasks you request, including through messaging platforms.',
      NSDownloadsFolderUsageDescription: 'Allow SlimeBot to access Downloads for tasks you request, including through messaging platforms.',
      NSRemovableVolumesUsageDescription: 'SlimeBot needs access to work with projects you choose on external drives.',
      NSMicrophoneUsageDescription: 'SlimeBot uses the microphone to transcribe voice input into the chat composer.',
    },
    singleArchFiles: 'node_modules/{@transcribe-cpp,@koromix}/**',
    x64ArchFiles: 'Contents/Resources/{bin/vendor/ripgrep/**,app.asar.unpacked/node_modules/{@transcribe-cpp,@koromix,koffi,transcribe-cpp}/**}',
    target: ['dmg', 'zip'],
  },
  win: {
    icon: 'resources/icon.ico',
    artifactName: 'SlimeBot-${version}-windows-${arch}.${ext}',
    target: ['nsis'],
  },
  nsis: {
    oneClick: false,
    perMachine: false,
    allowToChangeInstallationDirectory: true,
    installerLanguages: ['en_US', 'zh_CN'],
    displayLanguageSelector: true,
    include: 'scripts/installer.nsh',
  },
  publish: { provider: 'github', owner: 'natsuz0ra', repo: 'SlimeBot' },
}
