import QtQuick
import Quickshell
import Quickshell.Io
import "Model.js" as Model

// Runs the Go backend once for every monitor's copy of the widget.
Item {
  id: root
  property var shell: null
  property var manifest: null

  property var snapshot: ({status: "starting", faults: []})
  property var history: []
  // Why the last command failed: "invalid", "offline", "failed" or "".
  property string commandError: ""
  readonly property bool ready: snapshot.status === "ready"
  readonly property bool on: ready && snapshot.on === true

  // The speed being chosen, shown until the purifier confirms it; 0 for none.
  property int chosenSpeed: 0
  property string speedRequest: ""
  readonly property int speed: chosenSpeed || snapshot.speed || 0

  property int requestCounter: 0
  property int restartAttempt: 0
  property bool stopping: false
  readonly property string backendPath: decodeURIComponent(String(Qt.resolvedUrl("dyson-backend")).replace(/^file:\/\//, ""))

  function send(op, args) {
    if (!backend.running) return ""
    var command = Object.assign({}, args || {}, {id: String(++requestCounter), op: op})
    commandError = ""
    backend.write(JSON.stringify(command) + "\n")
    return command.id
  }

  function refresh() { send("refresh") }
  // Choosing a speed also turns the purifier on and leaves auto, so one that
  // is still waiting must not follow these.
  function setPower(on) { if (ready) { cancelSpeed(); send("setPower", {on: on}) } }
  function setAuto(on) { if (ready) { cancelSpeed(); send("setAuto", {on: on}) } }
  // While off, auto only shows what the purifier will do once it runs.
  function toggleAuto() { setAuto(!(on && snapshot.auto)) }
  function setNight(on) { if (ready) send("setNight", {on: on}) }

  // Collects quick changes from dragging or scrolling into one command.
  function setSpeed(value) {
    if (!ready) return
    chosenSpeed = Model.clampSpeed(value)
    speedDelay.restart()
    speedTimeout.restart()
  }
  function cancelSpeed() {
    speedDelay.stop()
    speedTimeout.stop()
    chosenSpeed = 0
  }
  // Scrolling must not switch the purifier on.
  function changeSpeed(delta) {
    if (on) setSpeed((speed || snapshot.manualSpeed || Model.minSpeed) + delta)
  }

  // The login asks for a password, so it runs in a terminal of its own.
  function signIn() {
    Quickshell.execDetached(["omarchy-launch-floating-terminal-with-presentation",
      Model.shellQuote(backendPath) + " login"])
  }

  // Only ever called by the Install button.
  function installBackend() {
    if (installer.running || !Model.needsInstall(snapshot.status)) return
    snapshot = ({status: "installing", faults: []})
    installer.running = true
  }

  function receive(line) {
    var message
    try { message = JSON.parse(line) } catch (e) { return }
    if (message.type === "snapshot") {
      restartAttempt = 0
      snapshot = message
      if (!ready || (!speedDelay.running && message.speed === chosenSpeed)) cancelSpeed()
    } else if (message.type === "history") {
      history = message.points || []
    } else if (message.type === "result" && message.ok !== true) {
      commandError = String(message.error || "failed")
      if (message.id === speedRequest && !speedDelay.running) cancelSpeed()
    }
  }

  Timer { id: speedDelay; interval: 150; onTriggered: root.speedRequest = root.send("setSpeed", {speed: root.chosenSpeed}) }
  // Falls back to the reported speed if the purifier never confirms.
  Timer { id: speedTimeout; interval: 3000; onTriggered: root.chosenSpeed = 0 }

  Process {
    id: backend
    command: [root.backendPath]
    stdinEnabled: true
    stdout: SplitParser { onRead: function(line) { root.receive(line) } }
    stderr: SplitParser { onRead: function(line) { console.info("dyson: " + line) } }
    onExited: function(exitCode) {
      root.cancelSpeed()
      // dyson-backend exits with 3 if there is no backend for this version.
      root.snapshot = ({status: exitCode === 3 ? "missing" : "backend", faults: []})
      if (root.stopping || exitCode === 3) return
      restart.interval = Math.min(60000, 1000 * Math.pow(2, root.restartAttempt++))
      restart.restart()
    }
  }
  Process {
    id: installer
    command: [root.backendPath.replace(/dyson-backend$/, "install-backend")]
    stdout: SplitParser { onRead: function(line) { console.info("dyson: " + line) } }
    stderr: SplitParser { onRead: function(line) { console.warn("dyson: " + line) } }
    onExited: function(exitCode) {
      if (root.stopping) return
      root.snapshot = ({status: exitCode === 0 ? "starting" : "installFailed", faults: []})
      if (exitCode === 0) backend.running = true
    }
  }
  Timer { id: restart; onTriggered: if (!root.stopping) backend.running = true }
  Component.onCompleted: backend.running = true
  Component.onDestruction: { stopping = true; backend.running = false }
}
