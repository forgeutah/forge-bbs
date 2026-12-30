import Foundation
import Testing

@testable import ForgeBBSKit

/// The address of a forge-bbs in dev mode, or nil to skip the tests that
/// need one. ../scripts/test-ios.sh starts one and sets this.
private let server = ProcessInfo.processInfo.environment["FORGE_BBS_TEST_URL"]

private func member(_ name: String) throws -> BBS {
    try BBS(session: Session(baseURL: server!, secret: .dev(name)))
}

@Test func aBadAddressIsRefusedBeforeAnythingIsSent() {
    #expect(throws: BbsError.self) {
        try BBS(session: Session(baseURL: "bbs.forgeut.dev", secret: .dev("kit")))
    }
    // A real session is never sent in the clear.
    #expect(throws: BbsError.self) {
        try BBS(session: Session(baseURL: "http://bbs.forgeut.dev", secret: .proxySession("abc")))
    }
}

@Test func theSessionSurvivesBeingStored() throws {
    let session = Session(baseURL: "https://bbs.forgeut.dev", secret: .proxySession("abc"))
    let stored = try JSONEncoder().encode(session)
    #expect(try JSONDecoder().decode(Session.self, from: stored) == session)
}

@Test func signInIsTheCoresToDescribe() throws {
    #expect(try signInUrl(baseUrl: "https://bbs.forgeut.dev") == "https://bbs.forgeut.dev/api/v1/me")
    #expect(signInFinished(baseUrl: "https://bbs.forgeut.dev", url: "https://bbs.forgeut.dev/api/v1/me"))
    #expect(!signInFinished(baseUrl: "https://bbs.forgeut.dev", url: "https://auth.forgeut.dev/"))
    #expect(sessionCookieName() == "forge_session")
}

@Test(.enabled(if: server != nil)) func callsComeBackOffTheMainThread() async throws {
    let kit = try member("kit")
    let home = try await kit { try $0.home() }
    #expect(home.member.handle == "kit")
    #expect(home.rooms.first?.name == "lobby")

    // What the server refuses arrives as the error it means, with words
    // for the member.
    do {
        _ = try await kit { try $0.board(slug: "nope") }
        Issue.record("an unknown board was found")
    } catch let error as BbsError {
        #expect(error == .NotFound(reason: "There is no board called nope."))
        #expect(error.forMember == "There is no board called nope.")
        #expect(BbsError.SignedOut.forMember == "You are signed out.")
    }
}

@Test(.enabled(if: server != nil)) func eventsArriveAsAStream() async throws {
    let listener = try member("kit-listener")
    let speaker = try member("kit-speaker")
    _ = try await listener { try $0.home() }

    var heard: [LiveSignal] = []
    for await signal in listener.events() {
        heard.append(signal)
        if signal == .state(.live) {
            // Connected: now there is something to hear.
            _ = try await speaker { try $0.say(room: "lobby", body: "hello from swift") }
        }
        if case .event(.chat(room: "lobby", mine: false)) = signal { break }
    }
    #expect(heard.first == .state(.connecting))
    #expect(heard.contains(.state(.live)))

    let room = try await listener { try $0.chat(room: "lobby", after: nil) }
    #expect(room.messages.last?.body == "hello from swift")
    #expect(room.messages.last?.createdAt.ago == "now")
}
