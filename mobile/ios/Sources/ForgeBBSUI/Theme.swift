import SwiftUI

/// The BBS's colours, as in the terminal (`internal/tui/styles.go`) and the
/// web front end.
enum Theme {
    static let background = Color(hex: 0x0B0E13)
    static let panel = Color(hex: 0x11151C)
    static let raised = Color(hex: 0x181D26)
    static let line = Color(hex: 0x2E3645)
    static let text = Color(hex: 0xC8CFDB)
    static let dim = Color(hex: 0x97A1B3)
    static let flame = Color(hex: 0xC04058)
    static let ember = Color(hex: 0xF26B7A)
    static let green = Color(hex: 0x4ADE80)
    static let cyan = Color(hex: 0x67E8F9)
    static let amber = Color(hex: 0xFBBF24)
}

extension Color {
    init(hex: UInt32) {
        self.init(
            red: Double((hex >> 16) & 0xFF) / 255,
            green: Double((hex >> 8) & 0xFF) / 255,
            blue: Double(hex & 0xFF) / 255
        )
    }
}

extension Font {
    /// It is a BBS: everything is set in a fixed-width face.
    static func bbs(_ style: Font.TextStyle = .body, weight: Font.Weight = .regular) -> Font {
        .system(style, design: .monospaced).weight(weight)
    }
}

extension View {
    /// A list on the BBS's background, not the system's.
    func bbsList() -> some View {
        self.listStyle(.plain)
            .scrollContentBackground(.hidden)
            .background(Theme.background)
    }

    /// A row on the BBS's background.
    func bbsRow() -> some View {
        self.listRowBackground(Theme.background)
            .listRowSeparatorTint(Theme.line)
    }

    /// A small title in the bar, where the platform has one.
    func inlineTitle(_ title: String) -> some View {
        #if os(iOS)
            return self.navigationTitle(title).navigationBarTitleDisplayMode(.inline)
        #else
            return self.navigationTitle(title)
        #endif
    }

    /// For handles, addresses and skills: typed as they are.
    func typedAsIs() -> some View {
        #if os(iOS)
            return self.textInputAutocapitalization(.never).autocorrectionDisabled()
        #else
            return self.autocorrectionDisabled()
        #endif
    }
}

/// The line under a screen's title, and section headings.
struct Dim: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text).font(.bbs(.footnote)).foregroundStyle(Theme.dim)
    }
}

/// What to show where a list has nothing in it.
struct Empty: View {
    let head: String
    let body_: String
    init(_ head: String, _ body: String) {
        self.head = head
        self.body_ = body
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(head).font(.bbs())
            Dim(body_)
        }
        .padding(.vertical, 12)
        .bbsRow()
    }
}
