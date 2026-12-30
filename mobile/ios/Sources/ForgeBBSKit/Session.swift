import Foundation
import Security

/// Where the server is and who the member is to it. This is what the app
/// remembers between launches.
public struct Session: Codable, Equatable, Sendable {
    /// The server's address with no path: `https://bbs.forgeut.dev`.
    public var baseURL: String
    public var secret: Secret

    public enum Secret: Codable, Equatable, Sendable {
        /// The value of forge-proxy's session cookie, read from the web
        /// view once the member has signed in.
        case proxySession(String)
        /// A name, for a server in dev mode.
        case dev(String)
    }

    public init(baseURL: String, secret: Secret) {
        self.baseURL = baseURL
        self.secret = secret
    }

    var credential: Credential {
        switch secret {
        case .proxySession(let value): .proxySession(value: value)
        case .dev(let name): .dev(name: name)
        }
    }
}

/// Keeps the session in the keychain. It is a credential: it does not
/// belong in UserDefaults or a file.
public enum SessionStore {
    private static var query: [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: "dev.forgeut.bbs",
            kSecAttrAccount as String: "session",
        ]
    }

    public static func load() -> Session? {
        var find = query
        find[kSecReturnData as String] = true
        find[kSecMatchLimit as String] = kSecMatchLimitOne
        var found: CFTypeRef?
        guard SecItemCopyMatching(find as CFDictionary, &found) == errSecSuccess,
              let data = found as? Data
        else { return nil }
        return try? JSONDecoder().decode(Session.self, from: data)
    }

    /// Returns false when the keychain would not take it. The member is
    /// still signed in, until the app is next launched.
    @discardableResult
    public static func save(_ session: Session) -> Bool {
        guard let data = try? JSONEncoder().encode(session) else { return false }
        SecItemDelete(query as CFDictionary)
        var add = query
        add[kSecValueData as String] = data
        // Readable after the first unlock, and never copied to another
        // device in a backup.
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        return SecItemAdd(add as CFDictionary, nil) == errSecSuccess
    }

    public static func clear() {
        SecItemDelete(query as CFDictionary)
    }
}
