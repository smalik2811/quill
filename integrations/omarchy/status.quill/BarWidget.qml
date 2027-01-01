import QtQuick
import QtQuick.Shapes
import Quickshell.Io
import qs.Commons
import qs.Commons as Commons
import qs.Ui

// An outlined square in keyboard mode and an outlined equilateral triangle in
// pointer mode. Hidden while Quill is not running. Clicking it lists the
// connected keyboards, to choose the one Quill uses.
BarWidget {
  id: root
  moduleName: "status.quill"

  property string modePath: "/run/quill/mode"
  readonly property string mode: modeFile.text.trim()
  readonly property bool pointerMode: mode === "pointer"
  readonly property bool running: pointerMode || mode === "keyboard"

  property string quillCommand: "quill"
  property bool popupOpen: false
  property var keyboards: []
  property string errorKey: ""
  // The keyboard just clicked, shown as chosen until the list is read again.
  property string pickedId: ""

  function close() {
    closeTimer.stop()
    popupOpen = false
  }

  function openMenu() {
    closeTimer.stop()
    errorKey = ""
    popupOpen = true
    if (!listProcess.running) listProcess.running = true
  }

  // Device names are chosen by the device, so they only ever reach plain text.
  function readList(text) {
    try {
      var list = JSON.parse(text)
      keyboards = (Array.isArray(list.keyboards) ? list.keyboards : []).slice(0, 12)
      errorKey = ""
      if (!selectProcess.running) pickedId = ""
    } catch (e) {
      errorKey = "menu.unavailable"
    }
  }

  function choose(id) {
    if (selectProcess.running) return
    closeTimer.stop()
    errorKey = ""
    pickedId = id
    selectProcess.command = [root.quillCommand, "keyboard", "select", id]
    selectProcess.running = true
  }

  function detail(keyboard) {
    var known = ["built-in", "usb", "bluetooth", "virtual"]
    return strings.t("connection." + (known.indexOf(keyboard.connection) >= 0 ? keyboard.connection : "other"))
  }

  onRunningChanged: if (!running) close()

  Process {
    id: listProcess
    command: [root.quillCommand, "keyboard", "list", "--json"]
    stdout: StdioCollector { id: listOutput }
    onExited: function(exitCode) {
      if (exitCode === 0) root.readList(listOutput.text)
      else root.errorKey = "menu.unavailable"
    }
  }

  Process {
    id: selectProcess
    onExited: function(exitCode) {
      if (exitCode === 0) {
        closeTimer.restart()
      } else {
        root.pickedId = ""
        root.errorKey = "menu.failed"
      }
    }
  }

  // Leaves the menu up long enough to see the choice land.
  Timer {
    id: closeTimer
    interval: 500
    onTriggered: root.close()
  }

  visible: running
  implicitWidth: running ? button.implicitWidth : 0
  implicitHeight: running ? button.implicitHeight : 0

  WatchedFile { id: modeFile; path: root.modePath }

  // A file cannot be watched before its directory exists, so look again until
  // Quill has started once. After that, changes arrive through the watch.
  Timer {
    interval: 3000
    repeat: true
    running: root.mode === ""
    onTriggered: modeFile.reread()
  }

  Translations { id: strings; directory: Qt.resolvedUrl("i18n") }

  WidgetButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    labelVisible: false
    hasVisualContent: root.running
    fixedWidth: root.vertical ? -1 : Style.bar.iconSlot
    fixedHeight: root.vertical ? Style.bar.iconSlot : -1
    onPressed: root.popupOpen ? root.close() : root.openMenu()
    tooltipText: root.pointerMode ? strings.t("tooltip.pointer") : strings.t("tooltip.keyboard")

    Rectangle {
      visible: !root.pointerMode
      anchors.centerIn: parent
      width: Style.bar.iconSize
      height: width
      radius: 3
      color: "transparent"
      border.width: triangle.stroke
      border.color: button.foreground
    }

    Shape {
      id: triangle
      readonly property real stroke: 2

      // An equilateral triangle with rounded corners, measured along the
      // middle of the stroke. Rounding by r starts r * sqrt(3) before each
      // corner, and pulls the top in by r and each side by r * (sqrt(3) - 1).
      readonly property real side: Style.bar.iconSize + 1
      readonly property real rise: side * Math.sqrt(3) / 2
      readonly property real r: 1.5
      readonly property real cut: r * Math.sqrt(3)
      readonly property real cutX: cut / 2
      readonly property real cutY: cut * Math.sqrt(3) / 2

      // The unrounded corners, placed so the painted shape fills this item.
      readonly property real x0: stroke / 2 - r * (Math.sqrt(3) - 1)
      readonly property real x1: x0 + side
      readonly property real xMid: x0 + side / 2
      readonly property real y0: stroke / 2 - r
      readonly property real y1: y0 + rise

      visible: root.pointerMode
      anchors.centerIn: parent
      width: x1 + x0
      height: y1 + stroke / 2
      preferredRendererType: Shape.CurveRenderer

      ShapePath {
        strokeColor: button.foreground
        strokeWidth: triangle.stroke
        fillColor: "transparent"
        startX: triangle.xMid + triangle.cutX
        startY: triangle.y0 + triangle.cutY
        PathLine { x: triangle.x1 - triangle.cutX; y: triangle.y1 - triangle.cutY }
        PathArc { x: triangle.x1 - triangle.cut; y: triangle.y1; radiusX: triangle.r; radiusY: triangle.r }
        PathLine { x: triangle.x0 + triangle.cut; y: triangle.y1 }
        PathArc { x: triangle.x0 + triangle.cutX; y: triangle.y1 - triangle.cutY; radiusX: triangle.r; radiusY: triangle.r }
        PathLine { x: triangle.xMid - triangle.cutX; y: triangle.y0 + triangle.cutY }
        PathArc { x: triangle.xMid + triangle.cutX; y: triangle.y0 + triangle.cutY; radiusX: triangle.r; radiusY: triangle.r }
      }
    }
  }

  component MenuText: Text {
    textFormat: Text.PlainText
    elide: Text.ElideRight
    color: Commons.Color.popups.text
    font.family: Style.font.family
    font.pixelSize: Style.font.body
  }

  component MenuRow: CursorSurface {
    id: row
    property string title: ""
    property string subtitle: ""
    property bool chosen: false
    signal picked()

    width: parent ? parent.width : 0
    height: rowText.implicitHeight + Style.space(12)
    foreground: Commons.Color.popups.text
    hasCursor: rowMouse.containsMouse

    // The same square as the bar icon, filled for the keyboard in use.
    Rectangle {
      id: mark
      anchors.left: parent.left
      anchors.leftMargin: Style.space(8)
      anchors.verticalCenter: parent.verticalCenter
      width: Style.space(10)
      height: width
      radius: 3
      color: row.chosen ? Commons.Color.popups.text : "transparent"
      border.width: 1.5
      border.color: Commons.Color.popups.text
      opacity: row.chosen ? 1 : 0.5
    }

    Column {
      id: rowText
      anchors.left: mark.right
      anchors.right: parent.right
      anchors.leftMargin: Style.space(10)
      anchors.rightMargin: Style.space(8)
      anchors.verticalCenter: parent.verticalCenter
      MenuText { width: parent.width; text: row.title }
      MenuText { width: parent.width; text: row.subtitle; font.pixelSize: Style.font.caption; opacity: 0.7 }
    }

    MouseArea {
      id: rowMouse
      anchors.fill: parent
      hoverEnabled: true
      cursorShape: Qt.PointingHandCursor
      onClicked: row.picked()
    }
  }

  component Menu: Column {
    spacing: Style.space(4)

    MenuText {
      width: parent.width
      text: strings.t("menu.title")
      font.bold: true
      bottomPadding: Style.space(4)
    }
    MenuText {
      visible: root.errorKey !== ""
      width: parent.width
      wrapMode: Text.WordWrap
      text: root.errorKey !== "" ? strings.t(root.errorKey) : ""
      font.pixelSize: Style.font.caption
    }
    Repeater {
      model: root.keyboards
      MenuRow {
        required property var modelData
        title: String(modelData.name)
        subtitle: root.detail(modelData)
        chosen: root.pickedId !== "" ? modelData.id === root.pickedId : modelData.active === true
        onPicked: root.choose(String(modelData.id))
      }
    }
  }

  PopupCard {
    id: popup
    anchorItem: root
    bar: root.bar
    owner: root
    open: root.popupOpen
    contentWidth: popup.fittedContentWidth(Style.space(300))
    contentHeight: popup.fittedContentHeight(menu.implicitHeight)

    Menu { id: menu; width: parent.width }
  }
}
