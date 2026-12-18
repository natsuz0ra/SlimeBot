const { appendFileSync, statSync } = require('node:fs')

// Matches exitLocalHostListen in cmd/server/main.go.
const localHostListenExit = 73
const safeVersion = value => typeof value === 'string' &&
  /^(?:dev|v?\d+\.\d+\.\d+(?:[-+][a-z0-9.-]{1,32})?)$/i.test(value) ? value : null

function createBackendDiagnostics({ executable, version, logPath }) {
  let connectedVersion

  function fileState() {
    try {
      return statSync(executable).isFile() ? 'present' : 'invalid'
    } catch (error) {
      if (error.code === 'ENOENT' || error.code === 'ENOTDIR') return 'missing'
      if (error.code === 'EACCES' || error.code === 'EPERM') return 'permission'
      return 'unknown'
    }
  }

  function record(event, { reason, exitCode, signal, backendVersion } = {}) {
    if (event === 'attached') connectedVersion = safeVersion(backendVersion)
    const state = fileState()
    const entry = {
      time: new Date().toISOString(),
      event,
      reason: reason ?? null,
      version: connectedVersion ?? safeVersion(version),
      executable: state,
      exitCode: Number.isInteger(exitCode) ? exitCode : null,
      signal: /^SIG[A-Z0-9]+$/.test(signal ?? '') ? signal : null,
    }
    try { appendFileSync(logPath, JSON.stringify(entry) + '\n', 'utf8') } catch {}
    return state
  }

  function failure({ state = fileState(), code, exitCode } = {}) {
    let kind = 'startup'
    if (code === 'EACCES' || code === 'EPERM' || state === 'permission') kind = 'permission'
    else if (state === 'missing') kind = 'missing'
    else if (state === 'invalid') kind = 'invalid'
    else if (exitCode === localHostListenExit || code === 'EADDRINUSE') kind = 'listen'
    else if (Number.isInteger(exitCode)) kind = 'exit'
    else if (code === 'connection-lost') kind = 'lost'
    return Object.assign(new Error(backendFailureDetail({ backendFailure: kind, exitCode }, (_, en) => en)), {
      code: code ?? 'SLIMEBOT_BACKEND_UNAVAILABLE', backendFailure: kind, exitCode,
    })
  }

  return { fileState, record, failure }
}

function backendFailureDetail(error, label) {
  switch (error?.backendFailure) {
    case 'missing':
      return label('找不到 SlimeBot 后端程序。请查看安全软件的隔离记录，并从可信的 SlimeBot 安装包修复安装。',
        'The SlimeBot backend executable is missing. Check security software quarantine records and repair the installation using a trusted SlimeBot installer.')
    case 'permission':
      return label('系统拒绝访问 SlimeBot 后端程序或其运行目录。', 'The system denied access to the SlimeBot backend or its working directory.')
    case 'invalid':
      return label('SlimeBot 后端路径没有指向可执行文件。请使用可信安装包修复安装。', 'The SlimeBot backend path does not point to a file. Repair the installation using a trusted installer.')
    case 'listen':
      return label('SlimeBot 后端无法监听本地端口。', 'The SlimeBot backend could not listen on a local port.')
    case 'exit':
      return label(`SlimeBot 后端已退出，退出码为 ${error.exitCode}。`, `The SlimeBot backend exited with status ${error.exitCode}.`)
    case 'lost':
      return label('与 SlimeBot 本地后端的连接已断开。', 'The connection to the SlimeBot backend was lost.')
    case 'startup':
      return label('SlimeBot 后端未能完成启动。', 'The SlimeBot backend did not finish starting.')
    default:
      return error.message
  }
}

module.exports = { createBackendDiagnostics, backendFailureDetail }
