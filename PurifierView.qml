pragma ComponentBehavior: Bound
import QtQuick
import qs.Commons
import qs.Commons as Commons
import qs.Ui
import "Model.js" as Model

// Everything inside the panel.
Column {
  id: root

  property QtObject bar: null
  property var service: null
  readonly property var snapshot: service ? service.snapshot : ({status: "starting", faults: []})
  readonly property bool ready: snapshot.status === "ready"
  readonly property bool on: ready && snapshot.on === true
  readonly property string level: Model.airLevel(snapshot.pm25)
  readonly property string faults: Model.faultList(snapshot.faults)
  readonly property color foreground: Commons.Color.popups.text
  readonly property color dim: Qt.darker(foreground, 1.4)
  readonly property color urgent: Commons.Color.urgent
  readonly property string fontFamily: Style.font.family

  signal signInRequested()
  signal installRequested()

  function toggle(what) {
    if (!ready) return
    if (what === "power") service.setPower(!snapshot.on)
    else if (what === "auto") service.toggleAuto()
    else if (what === "night") service.setNight(!snapshot.night)
  }
  function format(value, unit) {
    return Model.isNumber(value) ? Commons.I18n.formatNumber(value) + (unit || "") : "–"
  }
  function levelColor(name) {
    if (name === "high") return urgent
    return name === "elevated" ? Commons.Color.warning : foreground
  }

  spacing: Style.space(14)

  Commons.Translations { id: strings; directory: Qt.resolvedUrl("i18n") }

  PanelHero {
    width: parent.width
    foreground: root.foreground
    fontFamily: root.fontFamily
    title: root.snapshot.name || "Dyson HushJet"
    meta: root.ready ? Model.modeText(root.snapshot, root.service.speed, strings.t, Commons.I18n.formatNumber) : ""
    iconOpacity: root.on ? 1 : 0.5
    iconComponent: Component {
      PanelText {
        text: root.ready && !root.on ? "󰠝" : "󰈐"
        font.pixelSize: Style.font.display
      }
    }
    trailingControl: Component {
      ToggleSwitch {
        visible: root.ready
        checked: root.on
        foreground: root.foreground
        onToggled: root.toggle("power")
      }
    }
  }

  // Why there is nothing to show, and what to do about it.
  Column {
    visible: !root.ready
    width: parent.width
    spacing: Style.space(10)

    PanelText {
      width: parent.width
      wrapMode: Text.WordWrap
      text: root.ready ? "" : strings.t(Model.problemKey(root.snapshot.status))
    }
    Button {
      readonly property bool installs: Model.needsInstall(root.snapshot.status)
      visible: installs || Model.needsLogin(root.snapshot.status)
      text: strings.t(installs ? "action.install" : "action.signIn")
      bordered: true
      foreground: root.foreground
      fontFamily: root.fontFamily
      onClicked: installs ? root.installRequested() : root.signInRequested()
    }
  }

  Row {
    visible: root.ready
    width: parent.width

    Repeater {
      model: [
        {label: "PM2.5", value: root.snapshot.pm25, color: root.levelColor(root.level)},
        {label: "PM10", value: root.snapshot.pm10, color: root.foreground}
      ]

      Column {
        id: reading
        required property var modelData
        width: root.width / 2
        spacing: Style.space(2)

        PanelText { text: reading.modelData.label; color: root.dim; font.pixelSize: Style.font.bodySmall }
        Row {
          spacing: Style.space(5)
          PanelText {
            id: figure
            text: root.format(reading.modelData.value)
            color: reading.modelData.color
            font.pixelSize: Style.font.display
            font.bold: true
          }
          PanelText {
            anchors.baseline: figure.baseline
            text: "µg/m³"
            color: root.dim
            font.pixelSize: Style.font.bodySmall
          }
        }
      }
    }
  }

  Column {
    visible: root.ready
    width: parent.width
    spacing: Style.space(4)

    PanelText {
      text: strings.t("air." + root.level)
      color: root.levelColor(root.level)
      font.pixelSize: Style.font.bodySmall
    }
    AirChart {
      width: parent.width
      points: root.service ? root.service.history : []
      foreground: root.foreground
    }
  }

  PanelSeparator { visible: root.ready; width: parent.width; foreground: root.foreground }

  Column {
    visible: root.ready
    width: parent.width
    spacing: Style.space(6)

    Item {
      width: parent.width
      height: speedLabel.implicitHeight
      PanelText { id: speedLabel; text: strings.t("speed.label"); color: root.dim; font.pixelSize: Style.font.bodySmall }
      PanelText {
        anchors.right: parent.right
        text: {
          if (!root.on) return "–"
          return root.service.speed ? root.format(root.service.speed) : strings.t("speed.auto")
        }
        font.pixelSize: Style.font.bodySmall
      }
    }
    PanelSlider {
      width: parent.width
      bar: root.bar
      minimum: Model.minSpeed
      maximum: Model.maxSpeed
      step: 1
      integer: true
      tickCount: Model.maxSpeed
      // In auto the purifier keeps its speed to itself; show the last one chosen.
      value: root.service ? root.service.speed || root.snapshot.manualSpeed || Model.minSpeed : Model.minSpeed
      opacity: root.on && (!root.snapshot.auto || root.service.chosenSpeed) ? 1 : 0.45
      onMoved: function(value) { root.service.setSpeed(value) }
    }
  }

  Row {
    id: modes
    visible: root.ready
    width: parent.width
    spacing: Style.space(8)

    Repeater {
      model: [
        {name: "auto", icon: "󱜝", on: root.on && root.snapshot.auto === true},
        {name: "night", icon: "󰖔", on: root.snapshot.night === true}
      ]

      Button {
        id: mode
        required property var modelData
        width: (modes.width - modes.spacing) / 2
        text: strings.t("toggle." + mode.modelData.name)
        iconText: mode.modelData.icon
        selected: mode.modelData.on
        bordered: true
        foreground: root.foreground
        fontFamily: root.fontFamily
        onClicked: root.toggle(mode.modelData.name)
      }
    }
  }

  Item {
    visible: root.ready
    width: parent.width
    height: hepa.implicitHeight

    PanelText {
      id: hepa
      text: strings.t("filter.hepa").arg(root.format(root.snapshot.hepaFilter, "%"))
      color: root.snapshot.hepaFilter <= Model.lowFilter && Model.isNumber(root.snapshot.hepaFilter) ? root.urgent : root.dim
      font.pixelSize: Style.font.bodySmall
    }
    PanelText {
      anchors.right: parent.right
      text: strings.t("filter.carbon").arg(root.format(root.snapshot.carbonFilter, "%"))
      color: root.snapshot.carbonFilter <= Model.lowFilter && Model.isNumber(root.snapshot.carbonFilter) ? root.urgent : root.dim
      font.pixelSize: Style.font.bodySmall
    }
  }

  PanelText {
    visible: text !== ""
    width: parent.width
    wrapMode: Text.WordWrap
    color: root.urgent
    font.pixelSize: Style.font.bodySmall
    text: {
      if (root.service && root.service.commandError) return strings.t("error." + root.service.commandError)
      return root.ready && root.faults ? strings.t("faults").arg(root.faults) : ""
    }
  }
}
