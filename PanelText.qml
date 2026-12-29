import QtQuick
import qs.Commons
import qs.Commons as Commons

// Plain text only: names and values come from the network.
Text {
  textFormat: Text.PlainText
  color: Commons.Color.popups.text
  font.family: Style.font.family
  font.pixelSize: Style.font.body
}
