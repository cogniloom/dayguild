import UIKit
import WebKit
import UserNotifications

private let domain: String = {
    switch Bundle.main.bundleIdentifier {
    case "com.teraniq.dayguild": return "dayguild.com"
    case "com.teraniq.dayguild.staging": return "dev.teraniq.com"
    default: fatalError("Unknown Dayguild bundle identifier")
    }
}()
private let app = "app.\(domain)"
private let sso = "accounts.\(domain)"
private let home = URL(string: "https://\(app)/")!

private func accepts(_ url: URL?, hosts: [String]) -> Bool {
    guard let u = url, u.scheme == "https", u.user == nil, u.password == nil,
          u.port == nil || u.port == 443, let host = u.host else { return false }
    return hosts.contains(host)
}

@main
final class App: UIResponder, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    var window: UIWindow?
    private let browser = Browser()

    func application(_ application: UIApplication,
                     didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]?) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        let window = UIWindow(frame: UIScreen.main.bounds)
        window.rootViewController = browser
        self.window = window
        window.makeKeyAndVisible()
        return true
    }

    func application(_ application: UIApplication, continue activity: NSUserActivity,
                     restorationHandler: @escaping ([UIUserActivityRestoring]?) -> Void) -> Bool {
        guard let u = activity.webpageURL, accepts(u, hosts: [app]), u.path == "/", u.query == nil else { return false }
        browser.open(u)
        return true
    }

    func applicationDidBecomeActive(_ application: UIApplication) { browser.refresh() }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken token: Data) {
        browser.register(token.map { String(format: "%02x", $0) }.joined())
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        browser.state(false)
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler done: @escaping (UNNotificationPresentationOptions) -> Void) {
        done([.banner, .sound])
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler done: @escaping () -> Void) {
        DispatchQueue.main.async {
            self.browser.open(URL(string: "#notifications", relativeTo: home)!.absoluteURL)
            done()
        }
    }
}

final class Browser: UIViewController, WKNavigationDelegate, WKScriptMessageHandler {
    private let prefs = UserDefaults.standard
    private var user = ""
    private var browser: WKWebView!
    private var enabled: Bool { !user.isEmpty && prefs.string(forKey: "owner") == user && !prefs.bool(forKey: "remove") }

    override func viewDidLoad() {
        super.viewDidLoad()
        let config = WKWebViewConfiguration()
        config.userContentController.add(self, name: "dayguildPush")
        browser = WKWebView(frame: .zero, configuration: config)
        browser.navigationDelegate = self
        browser.allowsBackForwardNavigationGestures = true
        browser.translatesAutoresizingMaskIntoConstraints = false
        view.backgroundColor = .systemBackground
        view.addSubview(browser)
        let safe = view.safeAreaLayoutGuide
        NSLayoutConstraint.activate([
            browser.topAnchor.constraint(equalTo: safe.topAnchor),
            browser.bottomAnchor.constraint(equalTo: safe.bottomAnchor),
            browser.leadingAnchor.constraint(equalTo: safe.leadingAnchor),
            browser.trailingAnchor.constraint(equalTo: safe.trailingAnchor)
        ])
        open(home)
    }

    func open(_ url: URL) {
        loadViewIfNeeded()
        browser.load(URLRequest(url: url))
    }

    func webView(_ view: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler decide: @escaping (WKNavigationActionPolicy) -> Void) {
        let url = action.request.url
        if accepts(url, hosts: [app, sso]) {
            if action.targetFrame == nil {
                decide(.cancel)
                view.load(action.request)
            } else { decide(.allow) }
            return
        }
        decide(.cancel)
        if let url, url.scheme == "https", action.navigationType == .linkActivated,
           action.sourceFrame.isMainFrame { UIApplication.shared.open(url) }
    }

    func webView(_ view: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) { user = "" }
    func webViewWebContentProcessDidTerminate(_ view: WKWebView) { open(home) }

    func webView(_ view: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        guard (error as NSError).code != NSURLErrorCancelled, presentedViewController == nil else { return }
        let dialog = UIAlertController(title: "Dayguild is unavailable", message: "Check your connection.", preferredStyle: .alert)
        dialog.addAction(UIAlertAction(title: "Retry", style: .default) { _ in self.open(home) })
        present(dialog, animated: true)
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        let origin = message.frameInfo.securityOrigin
        guard message.frameInfo.isMainFrame, origin.protocol == "https", origin.host == app,
              [0,443].contains(origin.port), accepts(browser.url, hosts: [app]),
              let action = message.body as? String else { return }
        if action.hasPrefix("ready:") {
            user = String(action.dropFirst(6))
            refresh()
        } else if action == "enable", !user.isEmpty {
            let expected = user
            UNUserNotificationCenter.current().requestAuthorization(options: [.alert,.sound,.badge]) { ok, _ in
                DispatchQueue.main.async {
                    guard ok, expected == self.user else { self.state(false); return }
                    self.prefs.set(expected, forKey: "owner")
                    self.prefs.set(false, forKey: "remove")
                    UIApplication.shared.registerForRemoteNotifications()
                }
            }
        } else if action == "disable" { disable() }
    }

    func refresh() {
        guard !user.isEmpty else { return }
        guard enabled else {
            if prefs.bool(forKey: "remove") { disable() }
            state(false)
            return
        }
        UNUserNotificationCenter.current().getNotificationSettings { settings in
            DispatchQueue.main.async {
                guard self.enabled else { return }
                if settings.authorizationStatus == .authorized { UIApplication.shared.registerForRemoteNotifications() }
                else { self.disable() }
            }
        }
    }

    func state(_ active: Bool) {
        browser?.evaluateJavaScript("if(location.origin==='https://\(app)')window.dayguildNativeState?.(\(active))")
    }

    private func disable() {
        guard !user.isEmpty, prefs.string(forKey: "owner") == user else { state(false); return }
        prefs.set(true, forKey: "remove")
        UIApplication.shared.unregisterForRemoteNotifications()
        UNUserNotificationCenter.current().removeAllDeliveredNotifications()
        update(nil)
    }

    func register(_ token: String) {
        guard enabled else { return }
        update(token)
    }

    private func update(_ next: String?) {
        let expected = user
        let args = ["oldToken": prefs.string(forKey: "token") ?? "", "nextToken": next ?? "", "owner": expected]
        browser.callAsyncJavaScript("""
            if (location.origin !== 'https://\(app)' || !window.dayguildNativeToken) return false;
            if (oldToken && oldToken !== nextToken && !await window.dayguildNativeToken('ios', oldToken, true, owner)) return false;
            return !nextToken || await window.dayguildNativeToken('ios', nextToken, false, owner);
            """, arguments: args, in: nil, in: .page) { result in
            guard self.user == expected, self.enabled == (next != nil) else { return }
            if case .success(let value) = result, value as? Bool == true {
                self.prefs.set(next, forKey: "token")
                if next == nil { self.prefs.removeObject(forKey: "owner") }
                self.state(next != nil)
            } else { self.state(false) }
        }
    }
}
