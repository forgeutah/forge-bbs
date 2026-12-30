import ForgeBBSKit
import SwiftUI
import WebKit

/// Signing in is forge-proxy's: the member does it in a web view, with
/// Slack, and the app keeps the session the proxy gives the web view. See
/// `session.rs` in the core for the whole of it.
struct SignInView: View {
    @Environment(AppModel.self) private var model
    @State private var server = "https://bbs.forgeut.dev"
    @State private var devName = ""
    @State private var signingIn: WebSignIn?
    @State private var busy = false
    @State private var problem: String?

    /// A plain http address can only be a server in dev mode, which takes a
    /// name and no sign-in.
    private var isDev: Bool { server.lowercased().hasPrefix("http://") }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Spacer()
            Text("forge-bbs").font(.bbs(.largeTitle, weight: .bold)).foregroundStyle(Theme.ember)
            Dim("The Forge Utah community BBS: posts, chat and people.")
            TextField("https://bbs.forgeut.dev", text: $server)
                .textFieldStyle(.roundedBorder)
                .typedAsIs()
            if isDev {
                TextField("sign in as (dev mode)", text: $devName)
                    .textFieldStyle(.roundedBorder)
                    .typedAsIs()
            }
            Button(action: start) {
                Text(isDev ? "Sign in" : "Sign in with Slack")
                    .font(.bbs(.body, weight: .semibold))
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .disabled(busy || (isDev && devName.trimmingCharacters(in: .whitespaces).isEmpty))
            if busy { ProgressView().tint(Theme.ember) }
            if let problem { Text(problem).foregroundStyle(Theme.amber).font(.bbs(.footnote)) }
            Spacer()
            Dim("Also at ssh bbs.forgeut.dev")
        }
        .padding(24)
        .onAppear { if let last = model.lastServer { server = last } }
        .sheet(item: $signingIn) { web in
            NavigationStack {
                WebSignInView(web: web) { value in
                    signingIn = nil
                    if let value {
                        enter(Session(baseURL: web.baseURL, secret: .proxySession(value)))
                    } else {
                        problem = "Signing in finished without a session. Try again."
                    }
                }
                .inlineTitle("Sign in")
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Cancel") { signingIn = nil }
                    }
                }
            }
        }
    }

    private func start() {
        problem = nil
        let base = server.trimmingCharacters(in: .whitespaces)
        if isDev {
            enter(Session(baseURL: base, secret: .dev(devName)))
            return
        }
        do {
            guard let url = URL(string: try signInUrl(baseUrl: base)) else { return }
            signingIn = WebSignIn(baseURL: base, start: url)
        } catch {
            problem = error.forMember
        }
    }

    private func enter(_ session: Session) {
        busy = true
        Task {
            problem = await model.signIn(session)
            busy = false
        }
    }
}

struct WebSignIn: Identifiable {
    let id = UUID()
    let baseURL: String
    let start: URL
}

/// A web view that walks through forge-proxy's sign-in and reports the
/// session cookie it ends up with, or nil if there is none.
@MainActor
struct WebSignInView {
    let web: WebSignIn
    let done: (String?) -> Void

    func makeCoordinator() -> Coordinator { Coordinator(web: web, done: done) }

    func makeWebView(_ coordinator: Coordinator) -> WKWebView {
        let configuration = WKWebViewConfiguration()
        // Nothing of the sign-in outlives it: the session goes to the
        // keychain and the web view's own copy is thrown away with it.
        configuration.websiteDataStore = .nonPersistent()
        let view = WKWebView(frame: .zero, configuration: configuration)
        view.navigationDelegate = coordinator
        view.load(URLRequest(url: web.start))
        return view
    }

    @MainActor
    final class Coordinator: NSObject, WKNavigationDelegate {
        let web: WebSignIn
        let done: (String?) -> Void
        private var finished = false

        init(web: WebSignIn, done: @escaping (String?) -> Void) {
            self.web = web
            self.done = done
        }

        func webView(
            _ webView: WKWebView, decidePolicyFor response: WKNavigationResponse
        ) async -> WKNavigationResponsePolicy {
            guard !finished, let url = response.response.url,
                  signInFinished(baseUrl: web.baseURL, url: url.absoluteString)
            else { return .allow }
            // Back on the BBS, past the proxy. There is nothing here to
            // show: take the session and go.
            finished = true
            let cookies = await webView.configuration.websiteDataStore.httpCookieStore.allCookies()
            let host = url.host ?? ""
            let session = cookies.first { cookie in
                let domain = cookie.domain.hasPrefix(".") ? String(cookie.domain.dropFirst()) : cookie.domain
                return cookie.name == sessionCookieName() && cookie.isSecure
                    && (host == domain || host.hasSuffix("." + domain))
            }
            done(session?.value)
            return .cancel
        }
    }
}

#if os(iOS)
    extension WebSignInView: UIViewRepresentable {
        func makeUIView(context: Context) -> WKWebView { makeWebView(context.coordinator) }
        func updateUIView(_ view: WKWebView, context: Context) {}
    }
#else
    extension WebSignInView: NSViewRepresentable {
        func makeNSView(context: Context) -> WKWebView { makeWebView(context.coordinator) }
        func updateNSView(_ view: WKWebView, context: Context) {}
    }
#endif
