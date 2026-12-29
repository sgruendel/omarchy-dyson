pragma ComponentBehavior: Bound
import QtQuick
import qs.Commons
import qs.Commons as Commons
import "Model.js" as Model

// PM2.5 and PM10 over the last 24 hours, with WHO's PM2.5 guideline as a dashed line.
Item {
  id: root

  property var points: []
  property color foreground: Commons.Color.foreground
  property color accent: Commons.Color.accent
  property color guideline: Commons.Color.warning
  readonly property real span: 24 * 3600 * 1000
  property real now: Date.now()
  readonly property var shown: Model.chartPoints(points, now, span)
  // PM10 comes first, so PM2.5 is drawn on top of it.
  readonly property var series: [
    {label: "PM10", key: "pm10", color: Util.alpha(foreground, 0.55), filled: false},
    {label: "PM2.5", key: "v", color: accent, filled: true}
  ].map(function(s) { return Object.assign(s, {points: Model.chartSeries(shown, s.key)}) })
  readonly property real maximum: Model.chartMaximum(series[0].points.concat(series[1].points))
  property var hovered: null

  implicitHeight: Style.space(84)

  onPointsChanged: { now = Date.now(); hovered = null }
  onHoveredChanged: canvas.requestPaint()
  onSeriesChanged: canvas.requestPaint()

  Commons.Translations { id: strings; directory: Qt.resolvedUrl("i18n") }

  Canvas {
    id: canvas
    anchors.left: parent.left
    anchors.right: parent.right
    anchors.top: parent.top
    anchors.bottom: legend.top
    anchors.bottomMargin: Style.space(4)
    onWidthChanged: requestPaint()
    onHeightChanged: requestPaint()

    function px(time) { return (time - (root.now - root.span)) / root.span * width }
    function py(value) { return height - 1 - value / root.maximum * (height - 2) }

    onPaint: {
      const ctx = getContext("2d")
      ctx.reset()
      if (width < 2 || height < 2) return

      ctx.lineWidth = 1
      ctx.strokeStyle = Util.alpha(root.foreground, 0.2)
      ctx.beginPath(); ctx.moveTo(0, height - 0.5); ctx.lineTo(width, height - 0.5); ctx.stroke()

      ctx.strokeStyle = Util.alpha(root.guideline, 0.6)
      ctx.beginPath()
      const y = Math.round(py(Model.pm25Guideline)) + 0.5
      for (let x = 0; x < width; x += 8) { ctx.moveTo(x, y); ctx.lineTo(Math.min(width, x + 4), y) }
      ctx.stroke()

      for (const s of root.series) for (const run of Model.chartRuns(s.points, 15 * 60 * 1000)) {
        const last = run[run.length - 1]
        ctx.beginPath()
        ctx.moveTo(px(run[0].t), py(run[0].v))
        for (let j = 1; j < run.length; ++j) ctx.lineTo(px(run[j].t), py(run[j].v))
        // A lone reading still leaves a mark.
        if (run.length === 1) ctx.lineTo(px(last.t) + 2, py(last.v))
        ctx.strokeStyle = s.color
        ctx.lineWidth = Math.max(1.5, Style.space(2))
        ctx.lineJoin = "round"
        ctx.stroke()
        if (!s.filled) continue
        ctx.lineTo(px(last.t), height); ctx.lineTo(px(run[0].t), height); ctx.closePath()
        ctx.fillStyle = Util.alpha(s.color, 0.15)
        ctx.fill()
      }

      if (root.hovered) for (const s of root.series) for (const p of Model.chartSeries([root.hovered], s.key)) {
        ctx.beginPath()
        ctx.arc(px(p.t), py(p.v), Style.space(3), 0, Math.PI * 2)
        ctx.fillStyle = root.foreground
        ctx.fill()
      }
    }

    MouseArea {
      anchors.fill: parent
      hoverEnabled: true
      acceptedButtons: Qt.NoButton
      onPositionChanged: function(mouse) {
        root.hovered = Model.nearestPoint(root.shown, root.now - root.span + mouse.x / width * root.span)
      }
      onExited: root.hovered = null
    }
  }

  // Glyphs from a fallback font must not make the row taller and move the chart.
  FontMetrics { id: metrics; font: caption.font }

  // Names the lines, and shows their values at the pointer.
  Row {
    id: legend
    anchors.left: parent.left
    anchors.bottom: parent.bottom
    height: metrics.height
    spacing: Style.space(12)

    Repeater {
      model: root.shown.length ? [root.series[1], root.series[0]] : []

      Row {
        id: entry
        required property var modelData
        spacing: Style.space(5)

        Rectangle {
          anchors.verticalCenter: parent.verticalCenter
          width: Style.space(10)
          height: Math.max(2, Style.space(2))
          color: entry.modelData.color
        }
        PanelText {
          color: caption.color
          font.pixelSize: caption.font.pixelSize
          text: {
            var value = root.hovered ? root.hovered[entry.modelData.key] : null
            return entry.modelData.label + (Model.isNumber(value) ? " " + Commons.I18n.formatNumber(value, 1) : "")
          }
        }
      }
    }
  }

  PanelText {
    id: caption
    anchors.left: legend.right
    anchors.right: parent.right
    anchors.bottom: parent.bottom
    height: metrics.height
    horizontalAlignment: root.shown.length ? Text.AlignRight : Text.AlignLeft
    elide: Text.ElideRight
    color: Qt.darker(root.foreground, 1.4)
    font.pixelSize: Style.font.caption
    text: root.hovered
      ? new Date(root.hovered.t).toLocaleTimeString(Qt.locale(Commons.I18n.formatLocale), Locale.ShortFormat).replace("\u202f", "\u00a0")
      : strings.t(root.shown.length ? "chart.caption" : "chart.empty")
  }
}
