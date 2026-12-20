import QtQuick
import Quickshell
import Quickshell.Io
import qs.Commons
import qs.Commons as Commons
import qs.Ui

BarWidget {
  id: root
  moduleName: "p.agent-meter"
  Commons.Translations { id: strings; directory: Qt.resolvedUrl("i18n") }
  implicitWidth: button.implicitWidth
  implicitHeight: button.implicitHeight
  property bool popupOpen: false
  property var accounts: []
  property bool failed: false
  function close() { popupOpen = false }

  FileView {
    id: hub
    path: Quickshell.env("HOME") + "/.config/agent-relay/hub"
    watchChanges: true
    onFileChanged: reload()
  }

  Process {
    id: usage
    command: [Quickshell.env("HOME") + "/.local/bin/ameter", "usage", "--json"]
    running: true
    stdout: StdioCollector {
      onStreamFinished: {
        try {
          const rows = []
          for (const t of JSON.parse(text).tools || []) {
            for (const a of t.accounts || []) {
              const limits = (a.limits || []).filter(l => ["five_hour","seven_day"].includes(l.key) || l.label)
              rows.push({name:(t.tool === "agy" ? "AGY" : t.tool) + " · " + a.name, active:a.active, limits:limits})
            }
          }
          root.accounts = rows
          root.failed = false
        } catch (e) { root.failed = true }
      }
    }
  }
  property string activity: ""
  Process {
    id: stats
    command: [Quickshell.env("HOME") + "/.local/bin/ameter", "stats", "--json"]
    stdout: StdioCollector {
      onStreamFinished: {
        try {
          const s = JSON.parse(text)
          root.activity = Commons.I18n.formatNumber(s.tokens) + " tokens · 24h"
        } catch (e) { root.activity = "" }
      }
    }
  }
  Timer {
    interval: 180000
    running: true
    repeat: true
    onTriggered: usage.running = true
  }

  WidgetButton {
    id: button
    anchors.fill: parent
    bar: root.bar
    text: {
      const values = []
      for (const a of root.accounts) {
        const l = a.limits.find(l => l.key === "seven_day")
        if (a.active && l) values.push(Math.round((1-l.used)*100) + "%")
      }
      return "󰓅 " + (root.failed ? "!" : values.join(" · "))
    }
    tooltipText: "Agent Meter"
    onPressed: function(mouseButton) {
      root.popupOpen = !root.popupOpen
      if (root.popupOpen) { usage.running = true; stats.running = true }
    }
  }

  component Label: Text {
    color: Commons.Color.popups.text
    font.family: Style.font.family
    font.pixelSize: Style.font.body
    textFormat: Text.PlainText
    elide: Text.ElideRight
  }
  PopupCard {
    id: popup
    anchorItem: root
    bar: root.bar
    owner: root
    open: root.popupOpen
    contentWidth: popup.fittedContentWidth(Style.space(320))
    contentHeight: popup.fittedContentHeight(column.implicitHeight)
    Column {
      id: column
      width: parent.width
      spacing: Style.space(10)
      Label { text: "Agent Meter"; font.bold: true; font.pixelSize: Style.font.subtitle }
      Label { width: parent.width; text: root.activity; visible: text.length > 0 }
      Label {
        visible: root.failed || !root.accounts.length
        text: root.failed ? strings.t("error") : strings.t("empty")
      }
      Repeater {
        model: root.accounts
        delegate: Column {
          required property var modelData
          width: column.width
          spacing: Style.space(5)
          Label { width: parent.width; text: (modelData.active ? "● " : "") + modelData.name; font.bold: true }
          Repeater {
            model: parent.modelData.limits
            delegate: Column {
              required property var modelData
              width: column.width
              spacing: Style.space(3)
              Label {
                width: parent.width
                text: (modelData.key === "five_hour" ? "5h" : (modelData.label || strings.t("week"))) + "   " + strings.t("balance").arg(Commons.I18n.formatNumber(Math.round((1-modelData.used)*100))) + (modelData.resets_at ? "  ·  " + Qt.formatDateTime(new Date(modelData.resets_at),"ddd HH:mm") : "")
              }
              Rectangle {
                width: parent.width
                height: Style.space(4)
                radius: height/2
                color: Qt.alpha(Commons.Color.popups.text,0.15)
                Rectangle {
                  width: parent.width * Math.max(0,1-modelData.used)
                  height: parent.height
                  radius: parent.radius
                  color: modelData.used >= 0.95 ? Commons.Color.urgent : Commons.Color.popups.text
                }
              }
            }
          }
        }
      }
      Label {
        text: strings.t("open")
        MouseArea {
          anchors.fill: parent
          onClicked: {
            const url = hub.text().trim()
            if (/^https?:\/\//.test(url)) Qt.openUrlExternally(url)
            root.close()
          }
        }
      }
    }
  }
}
