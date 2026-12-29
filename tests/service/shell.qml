import QtQuick
import Quickshell

// Runs the real Service against a stub that logs commands and never replies.
ShellRoot {
  id: root
  Service { id: service }

  function check(condition, message) {
    if (condition) return
    console.error("SERVICE TEST FAILED:", message)
    Qt.exit(1)
    throw new Error(message)
  }
  function report(values) {
    service.receive(JSON.stringify(Object.assign({type: "snapshot", status: "ready", on: true, auto: false,
      speed: 3, manualSpeed: 3, faults: []}, values)))
  }

  property var statuses: []
  Connections {
    target: service
    function onSnapshotChanged() {
      root.statuses.push(service.snapshot.status)
      if (service.snapshot.status === "missing" || service.snapshot.status === "installFailed") service.installBackend()
    }
  }
  Timer {
    interval: 20; repeat: true; running: true
    onTriggered: {
      if (!service.ready) return
      root.check(root.statuses.join() === "missing,installing,installFailed,installing,starting,ready",
        "a missing backend is installed when asked: " + root.statuses)
      service.installBackend()
      root.check(service.ready, "a working backend is not replaced")
      stop()
      root.check(service.history.length === 1, "history is delivered")
      service.changeSpeed(1)
      service.changeSpeed(1)
      root.check(service.speed === 5 && service.requestCounter === 0, "quick steps add up before one command")
      root.report({speed: 3})
      root.check(service.speed === 5, "an unrelated update keeps the chosen speed")
      sent.start()
    }
  }
  Timer {
    id: sent
    interval: 250
    onTriggered: {
      root.check(service.requestCounter === 1, "one command for both steps")
      root.report({speed: 5, manualSpeed: 5})
      root.check(service.chosenSpeed === 0 && service.speed === 5, "confirmation settles the speed")
      service.receive(JSON.stringify({type: "result", id: "1", ok: false, error: "failed"}))
      root.check(service.commandError === "failed", "failures are reported")
      root.report({on: false})
      service.changeSpeed(1)
      root.check(service.chosenSpeed === 0, "scrolling does not switch the purifier on")
      service.receive("not json")
      root.report({})
      service.changeSpeed(1)
      service.receive(JSON.stringify({type: "result", id: "0", ok: false, error: "failed"}))
      root.check(service.chosenSpeed === 4, "another command's failure keeps the chosen speed")
      service.setPower(false)
      root.check(service.chosenSpeed === 0 && service.requestCounter === 2, "switching off drops the chosen speed")
      service.changeSpeed(1)
      service.setAuto(true)
      root.check(service.chosenSpeed === 0 && service.requestCounter === 3, "auto drops the chosen speed")
      service.changeSpeed(1)
      root.report({status: "offline"})
      service.setPower(true)
      root.check(service.requestCounter === 3, "nothing is sent while offline")
      dropped.start()
    }
  }
  Timer {
    id: dropped
    interval: 250
    onTriggered: {
      root.check(service.requestCounter === 3, "a dropped speed is never sent")
      console.log("SERVICE TESTS PASSED")
      Qt.quit()
    }
  }
  Timer { interval: 5000; running: true; onTriggered: { console.error("SERVICE TEST TIMEOUT"); Qt.exit(1) } }
}
