pragma ComponentBehavior: Bound
import QtQuick
import qs.Commons
import qs.Ui

Panel {
  id: root
  moduleName: "sgruendel.dyson"
  // The bar widget answers IPC for both.
  manageIpc: false

  property var service: null
  property var anchorItem: null
  property var hostWidget: null
  readonly property var barIdentity: hostWidget || root

  function open() {
    controller.show()
    if (service) service.refresh()
  }
  function toggle() { if (opened) close(); else open() }
  function switchPanel(direction) {
    if (bar && typeof bar.switchPanelFrom === "function")
      return bar.switchPanelFrom(barIdentity, direction)
    return false
  }

  KeyboardPanel {
    id: panel
    anchorItem: root.anchorItem
    owner: root.barIdentity
    bar: root.bar
    open: root.opened
    focusTarget: panel.loadedContent
    contentWidth: panel.fittedContentWidth(Style.space(360))
    contentHeight: panel.fittedContentHeight(panel.loadedContentHeight)

    content: PanelKeyCatcher {
      implicitHeight: view.implicitHeight
      anchors.fill: parent
      onCloseRequested: root.close()
      onTabRequested: function(direction) { root.switchPanel(direction) }
      onMoveRequested: function(dx, dy) { if (root.service) root.service.changeSpeed(dx - dy) }
      onActivateRequested: view.toggle("power")
      onTextKey: function(text) {
        var key = text.toLowerCase()
        if (key === "p") view.toggle("power")
        else if (key === "a") view.toggle("auto")
        else if (key === "n") view.toggle("night")
        else if (key === "r" && root.service) root.service.refresh()
      }

      Flickable {
        anchors.fill: parent
        contentHeight: view.implicitHeight
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        interactive: contentHeight > height

        PurifierView {
          id: view
          width: parent.width
          bar: root.bar
          service: root.service
          onInstallRequested: root.service.installBackend()
          onSignInRequested: { root.close(); root.service.signIn() }
        }
      }
    }
  }
}
