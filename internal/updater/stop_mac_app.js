ObjC.import('AppKit')

function run(argv) {
  const bundleID = 'com.natsuzora.slimebot.desktop'
  const bundleURL = $.NSURL.fileURLWithPath(argv[0]).URLByResolvingSymlinksInPath
  const bundle = $.NSBundle.bundleWithURL(bundleURL)
  const bundlePath = ObjC.unwrap(bundleURL.path)
  if (bundle.isNil() || ObjC.unwrap(bundle.bundleIdentifier) !== bundleID || bundle.executableURL.isNil()) {
    throw new Error('Could not verify the installed SlimeBot bundle')
  }
  const executablePath = ObjC.unwrap(bundle.executableURL.URLByResolvingSymlinksInPath.path)
  if (!executablePath.startsWith(bundlePath + '/Contents/MacOS/')) {
    throw new Error('Could not verify the installed SlimeBot executable')
  }

  function matchingApps() {
    const running = $.NSRunningApplication.runningApplicationsWithBundleIdentifier(bundleID)
    const matches = []
    for (let index = 0; index < running.count; index++) {
      const app = running.objectAtIndex(index)
      if (app.isTerminated) continue
      if (app.bundleURL.isNil()) throw new Error('Could not verify the running SlimeBot bundle path')
      if (ObjC.unwrap(app.bundleURL.URLByResolvingSymlinksInPath.path) !== bundlePath) continue
      if (app.executableURL.isNil()) throw new Error('Could not verify the running SlimeBot executable')
      if (ObjC.unwrap(app.executableURL.URLByResolvingSymlinksInPath.path) !== executablePath) continue
      const pid = app.processIdentifier
      const launchedAt = app.launchDate.timeIntervalSince1970
      if (!Number.isSafeInteger(pid) || pid <= 1 || !Number.isFinite(launchedAt) || launchedAt <= 0) {
        throw new Error('Could not verify the running SlimeBot process')
      }
      matches.push({ app, pid, launchedAt })
    }
    return matches
  }

  const original = matchingApps()
  if (!original.length) return 'already-closed'

  function remainingApps() {
    const remaining = matchingApps()
    for (const current of remaining) {
      if (!original.some(target => target.pid === current.pid && target.launchedAt === current.launchedAt)) {
        throw new Error('SlimeBot reopened during the update. Close the app and retry.')
      }
    }
    return remaining
  }

  function waitForExit(seconds) {
    const deadline = Date.now() + seconds * 1000
    let remaining = remainingApps()
    while (remaining.length && Date.now() < deadline) {
      // NSRunningApplication refreshes its state between turns of the run loop.
      const nextCheck = $.NSDate.dateWithTimeIntervalSinceNow(0.2)
      $.NSRunLoop.currentRunLoop.runUntilDate(nextCheck)
      const delay = nextCheck.timeIntervalSinceNow
      if (delay > 0) $.NSThread.sleepForTimeInterval(delay)
      remaining = remainingApps()
    }
    return remaining
  }

  for (const { app, pid } of remainingApps()) {
    if (app.isTerminated) continue
    const signal = $.NSTask.launchedTaskWithLaunchPathArguments('/bin/kill', ['-TERM', String(pid)])
    signal.waitUntilExit
    if (signal.terminationStatus !== 0 && !app.isTerminated) {
      throw new Error('Could not request SlimeBot to exit')
    }
  }

  if (waitForExit(10).length) {
    // Ask LaunchServices to terminate the re-verified application instance.
    for (const { app } of remainingApps()) {
      if (!app.isTerminated) app.forceTerminate
    }
    if (waitForExit(5).length) throw new Error('SlimeBot did not exit. Close the app and retry.')
  }
  return 'stopped'
}
