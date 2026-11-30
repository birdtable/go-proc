// webhost.swift: a WKWebView host for proc's Sampling rows on macOS (memory_darwin_test.go). It
// loads a page that allocates 40 arrays of a million numbers, one every 100 ms, and once the last is
// held, writes an empty file at the path it was given, its only argument. It runs until it is ended.
import AppKit
import WebKit

let html = """
<html><body><p id=n>0</p><script>
const keep = [];
let n = 0;
function grow() {
  if (n < 40) { keep.push(new Array(1 << 20).fill(n)); n++; document.getElementById('n').textContent = n; setTimeout(grow, 100); return; }
  window.webkit.messageHandlers.held.postMessage(n);
}
grow();
</script></body></html>
"""

final class Host: NSObject, NSApplicationDelegate, WKScriptMessageHandler {
  let mark: String
  var window: NSWindow!
  init(mark: String) { self.mark = mark }
  func applicationDidFinishLaunching(_ note: Notification) {
    let config = WKWebViewConfiguration()
    config.userContentController.add(self, name: "held")
    window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 400, height: 300), styleMask: [.titled], backing: .buffered, defer: false)
    let web = WKWebView(frame: window.contentView!.bounds, configuration: config)
    window.contentView!.addSubview(web)
    web.loadHTMLString(html, baseURL: nil)
    window.orderFront(nil)
  }
  func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
    FileManager.default.createFile(atPath: mark, contents: nil)
  }
}

guard CommandLine.arguments.count == 2 else {
  FileHandle.standardError.write("usage: webhost <mark>\n".data(using: .utf8)!)
  exit(2)
}
let app = NSApplication.shared
let host = Host(mark: CommandLine.arguments[1])
app.delegate = host
app.setActivationPolicy(.accessory)
app.run()
