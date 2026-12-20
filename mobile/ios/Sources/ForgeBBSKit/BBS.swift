// The Rust core's types and functions are this module's too: importing
// ForgeBBSKit is all a screen needs.
@_exported import ForgeBBSCore
import Foundation

/// A signed-in member's connection to the BBS, as Swift wants it.
///
/// The core's `Client` blocks until the server answers. This runs each call
/// off the main thread and hands the answer back with `await`:
///
///     let feed = try await bbs { try $0.feed() }
///
/// What it throws is a `BbsError`. Show the member `error.forMember`.
public final class BBS: Sendable {
    public let session: Session
    private let client: Client

    /// Throws `BbsError.Config` for an address or credential that cannot be
    /// used. It does not talk to the server.
    public init(session: Session) throws {
        self.session = session
        client = try Client(config: Config(
            baseUrl: session.baseURL,
            credential: session.credential,
            userAgent: BBS.userAgent
        ))
    }

    /// Runs one or more calls on the core's client, off the main thread.
    public func callAsFunction<T: Sendable>(
        _ work: @escaping @Sendable (Client) throws -> T
    ) async throws -> T {
        let client = client
        return try await withCheckedThrowingContinuation { continuation in
            BBS.calls.async {
                continuation.resume(with: Result { try work(client) })
            }
        }
    }

    /// The live event stream. It connects when first read, reconnects by
    /// itself, and stops when whoever reads it stops. While it runs the
    /// member counts as here.
    public func events() -> AsyncStream<LiveSignal> {
        let client = client
        return AsyncStream(bufferingPolicy: .bufferingNewest(64)) { continuation in
            let watch = client.watch(listener: Relay { continuation.yield($0) })
            continuation.onTermination = { _ in watch.stop() }
        }
    }

    // Calls block a thread each, so they get threads of their own and stay
    // out of Swift's small pool for async work.
    private static let calls = DispatchQueue(
        label: "dev.forgeut.bbs.calls", qos: .userInitiated, attributes: .concurrent
    )

    private static let userAgent: String = {
        let version = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String
        return "forge-bbs-ios/\(version ?? "dev")"
    }()
}

/// One thing the live stream said: something changed, or the connection
/// did.
public enum LiveSignal: Sendable, Equatable {
    case event(LiveEvent)
    case state(LiveState)
}

/// Hands the core's callbacks, which arrive on its own thread, to a stream.
private final class Relay: LiveListener {
    private let yield: @Sendable (LiveSignal) -> Void

    init(_ yield: @escaping @Sendable (LiveSignal) -> Void) {
        self.yield = yield
    }

    func onEvent(event: LiveEvent) { yield(.event(event)) }
    func onState(state: LiveState) { yield(.state(state)) }
}

extension Int64 {
    /// A Unix time from the server as "now", "5m", "2h", "3d" or "2w".
    public var ago: String {
        ForgeBBSCore.ago(at: self, now: Int64(Date().timeIntervalSince1970))
    }
}

extension Error {
    /// What to tell the member about this error. For the BBS's own errors
    /// the words come from the core; `localizedDescription` would give the
    /// error's name instead.
    public var forMember: String {
        if let error = self as? BbsError { return describe(error: error) }
        return localizedDescription
    }
}
