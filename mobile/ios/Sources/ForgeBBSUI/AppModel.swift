import ForgeBBSKit
import Observation
import SwiftUI

/// What the whole app knows: whether the member is signed in, who they
/// are, and that something changed. Each screen loads its own content and
/// loads it again when a number here moves.
@MainActor
@Observable
public final class AppModel {
    public enum Phase: Equatable {
        /// Finding out whether a stored session still works.
        case launching
        /// There is a stored session, and the server could not be asked
        /// about it. Not the same as signed out: try again.
        case unreachable(String)
        case signedOut
        /// Signed in, profile never saved: the welcome step.
        case welcome
        case ready
    }

    public private(set) var phase: Phase = .launching
    public private(set) var home: Home?
    public private(set) var live: LiveState = .connecting
    /// Something to tell the member, shown as an alert until dismissed.
    public var problem: String?

    // These move when something of the kind changed. Screens reload on them.
    public private(set) var threadsRev = 0
    public private(set) var peopleRev = 0
    public private(set) var chatRev: [String: Int] = [:]

    /// The address the member last signed in to, to offer again.
    public private(set) var lastServer: String?

    private var bbs: BBS?
    private var listening: Task<Void, Never>?
    private var skippedWelcome = false

    public init() {}

    // ------------------------------------------------------------ sign-in

    /// Picks up where the last launch left off.
    public func start() async {
        guard phase == .launching else { return }
        guard let session = SessionStore.load() else {
            phase = .signedOut
            return
        }
        lastServer = session.baseURL
        if let problem = await enter(session, remember: false), phase == .launching {
            phase = .unreachable(problem)
        }
    }

    /// Asks again about the stored session, from the unreachable screen.
    public func retry() async {
        phase = .launching
        await start()
    }

    /// Signs in with a new session. Returns what went wrong, if anything.
    public func signIn(_ session: Session) async -> String? {
        await enter(session, remember: true)
    }

    @discardableResult
    private func enter(_ session: Session, remember: Bool) async -> String? {
        do {
            let bbs = try BBS(session: session)
            let home = try await bbs { try $0.home() }
            if remember { SessionStore.save(session) }
            self.bbs = bbs
            self.home = home
            lastServer = session.baseURL
            phase = home.onboarded || skippedWelcome ? .ready : .welcome
            listen()
            return nil
        } catch BbsError.SignedOut {
            signedOut()
            return "That sign-in did not take. Try again."
        } catch {
            // Not reachable is not signed out: a stored session is kept.
            return error.forMember
        }
    }

    /// Forgets the session on this device.
    public func signOut() {
        signedOut()
    }

    private func signedOut() {
        listening?.cancel()
        listening = nil
        SessionStore.clear()
        bbs = nil
        home = nil
        phase = .signedOut
    }

    public func skipWelcome() {
        skippedWelcome = true
        phase = .ready
    }

    public func finishedWelcome() async {
        await refreshHome()
        phase = .ready
    }

    // -------------------------------------------------------------- calls

    /// Runs calls on the BBS and returns what they answer, or nil when they
    /// fail, having said why in `problem`.
    public func run<T: Sendable>(_ work: @escaping @Sendable (Client) throws -> T) async -> T? {
        do {
            return try await attempt(work)
        } catch is CancellationError {
            return nil
        } catch {
            problem = error.forMember
            return nil
        }
    }

    /// Runs calls on the BBS and throws what goes wrong, for a form that
    /// shows it beside what was typed.
    public func attempt<T: Sendable>(_ work: @escaping @Sendable (Client) throws -> T) async throws -> T {
        guard let bbs else { throw BbsError.SignedOut }
        do {
            return try await bbs(work)
        } catch BbsError.SignedOut {
            signedOut()
            throw BbsError.SignedOut
        }
    }

    public func refreshHome() async {
        if let fresh = await run({ try $0.home() }) {
            home = fresh
        }
    }

    // --------------------------------------------------------------- live

    /// The app came to the front or left it. In the background nothing
    /// listens, and the member stops counting as here.
    public func setActive(_ active: Bool) {
        guard phase == .ready || phase == .welcome else { return }
        if active {
            guard listening == nil else { return }
            listen()
            reloadEverything()
            Task { await refreshHome() }
        } else {
            listening?.cancel()
            listening = nil
        }
    }

    private func listen() {
        guard let bbs else { return }
        listening?.cancel()
        listening = Task { [weak self] in
            var wasLive = false
            for await signal in bbs.events() {
                guard let self, !Task.isCancelled else { return }
                switch signal {
                case .state(.signedOut):
                    self.signedOut()
                    return
                case .state(let state):
                    self.live = state
                    if state == .live {
                        // Back after a gap: anything may have happened.
                        if wasLive { self.reloadEverything() }
                        wasLive = true
                    }
                case .event(let event):
                    self.apply(event)
                }
            }
        }
    }

    private func apply(_ event: LiveEvent) {
        switch event {
        case .chat(let room, _):
            chatRev[room, default: 0] += 1
        case .thread:
            threadsRev += 1
            Task { await refreshHome() }
        case .presence:
            peopleRev += 1
            Task { await refreshHome() }
        case .profile(let mine):
            peopleRev += 1
            if mine { Task { await refreshHome() } }
        }
    }

    private func reloadEverything() {
        threadsRev += 1
        peopleRev += 1
        for room in chatRev.keys { chatRev[room, default: 0] += 1 }
    }

    /// Something this device did that every list should show at once,
    /// without waiting for the event to come back round.
    public func changed() {
        threadsRev += 1
        Task { await refreshHome() }
    }
}
