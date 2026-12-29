import QtQuick
import qs.Commons as Commons
import qs.Ui
import "Model.js" as Model

BarWidget {
  id: root
  moduleName: "sgruendel.dyson"

  readonly property var service: bar && bar.shell && typeof bar.shell.serviceFor === "function"
    ? bar.shell.serviceFor(moduleName) : null
  // Writable only so omarchy agent look plugin can preview states.
  property var snapshot: service ? service.snapshot : ({status: "starting", faults: []})
  readonly property bool ready: snapshot.status === "ready"
  readonly property string metric: String(setting("barMetric", "pm25"))
  readonly property string value: {
    if (!ready || vertical) return ""
    if (metric === "pm25" && Model.isNumber(snapshot.pm25)) return Commons.I18n.formatNumber(snapshot.pm25)
    if (metric === "speed" && snapshot.on)
      return snapshot.auto ? strings.t("speed.auto") : Commons.I18n.formatNumber(service ? service.speed : snapshot.speed)
    return ""
  }

  // The bar opens, closes and switches panels through these.
  readonly property bool opened: panel.opened
  readonly property bool popoutSwitchClosing: panel.popoutSwitchClosing
  function open() { panel.open() }
  function close() { panel.close() }
  function closeForPopoutSwitch() { panel.closeForPopoutSwitch() }

  implicitWidth: button.implicitWidth
  implicitHeight: button.implicitHeight

  Commons.Translations { id: strings; directory: Qt.resolvedUrl("i18n") }

  PurifierPanel {
    id: panel
    bar: root.bar
    settings: root.settings
    service: root.service
    anchorItem: button
    hostWidget: root
  }

  // Every monitor has a copy of this widget; ShellIpc lets only one answer.
  Commons.ShellIpc {
    target: root.moduleName

    function toggle(): void { panel.toggle() }
    function open(): void { panel.open() }
    function close(): void { panel.close() }
    function power(): void { if (root.service) root.service.setPower(!root.snapshot.on) }
    function auto(): void { if (root.service) root.service.toggleAuto() }
    function night(): void { if (root.service) root.service.setNight(!root.snapshot.night) }
    function speed(value: int): void { if (root.service) root.service.setSpeed(value) }
  }

  WidgetButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    text: (root.ready && !root.snapshot.on ? "󰠝" : "󰈐") + (root.value ? " " + root.value : "")
    active: Model.needsAttention(root.snapshot)
    dimmed: !root.ready || !root.snapshot.on
    tooltipText: {
      if (!root.ready) return strings.t(Model.problemKey(root.snapshot.status))
      return [Model.modeText(root.snapshot, root.service ? root.service.speed : root.snapshot.speed,
        strings.t, Commons.I18n.formatNumber)]
        .concat(Model.particleLines(root.snapshot, Commons.I18n.formatNumber)).join("\n")
    }
    onPressed: function(mouseButton) {
      if (mouseButton === Qt.MiddleButton) {
        if (root.service) root.service.setPower(!root.snapshot.on)
      } else if (mouseButton === Qt.LeftButton) panel.toggle()
    }
    onWheelMoved: function(delta) { if (root.service && delta !== 0) root.service.changeSpeed(delta > 0 ? 1 : -1) }
  }
}
