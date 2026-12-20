import ForgeBBSKit
import SwiftUI

/// A post's body: text with its links and mentions, and blocks of code.
/// The server has already read it into these; nothing is parsed here.
struct BodyView: View {
    let blocks: [Block]

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(blocks.enumerated()), id: \.offset) { _, block in
                if block.code {
                    ScrollView(.horizontal, showsIndicators: false) {
                        Text(block.text).font(.bbs(.footnote)).padding(10)
                    }
                    .background(Theme.raised)
                    .clipShape(RoundedRectangle(cornerRadius: 6))
                } else {
                    Text(attributed(block.spans))
                }
            }
        }
    }
}

/// Spans as one run of text. A mention is a link to the person, at an
/// address only this app opens.
func attributed(_ spans: [Span]) -> AttributedString {
    var out = AttributedString()
    for span in spans {
        var run = AttributedString(span.text)
        switch span.kind {
        case .text:
            break
        case .link:
            run.link = URL(string: span.target)
            run.foregroundColor = Theme.cyan
            run.underlineStyle = .single
        case .mention:
            run.link = URL(string: "forgebbs://person/\(span.target)")
            run.foregroundColor = Theme.ember
        }
        out += run
    }
    return out
}

struct ThreadView: View {
    let id: Int64
    @Environment(AppModel.self) private var model
    @State private var page: ThreadPage?
    @State private var draft = ""
    /// The reply being answered, or nil to answer the post itself.
    @State private var replyTo: Post?
    @State private var sending = false
    @State private var path: Route?

    /// Replies nest as deep as people take them; the indent stops here.
    private static let deepest: UInt32 = 6

    var body: some View {
        List {
            if let page {
                VStack(alignment: .leading, spacing: 4) {
                    Text(page.thread.title).font(.bbs(.title3, weight: .bold))
                    Dim(page.thread.board + " · " + page.thread.meta)
                }
                .bbsRow()
                ForEach(page.posts, id: \.id) { post in
                    row(post, in: page)
                }
            }
        }
        .bbsList()
        .inlineTitle(page?.thread.board ?? "")
        .safeAreaInset(edge: .bottom) { composer }
        .environment(\.openURL, OpenURLAction { url in
            guard url.scheme == "forgebbs", url.host == "person" else { return .systemAction }
            path = .person(url.lastPathComponent)
            return .handled
        })
        .navigationDestination(item: $path) { route in
            if case .person(let handle) = route { PersonView(handle: handle) }
        }
        .task(id: model.threadsRev) { await load() }
    }

    private func row(_ post: Post, in page: ThreadPage) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                NavigationLink(value: Route.person(post.author)) {
                    Text("@" + post.author).font(.bbs(.footnote, weight: .semibold)).foregroundStyle(Theme.ember)
                }
                .buttonStyle(.plain)
                Dim(post.createdAt.ago)
                if post.answer { Text("✓ answer").font(.bbs(.footnote)).foregroundStyle(Theme.green) }
                if post.helpful > 0 { Dim("+\(post.helpful) helpful") }
            }
            BodyView(blocks: post.blocks)
            HStack(spacing: 18) {
                Button("reply") { replyTo = post.opening ? nil : post }
                if !post.mine {
                    Button(post.markedByMe ? "helpful ✓" : "helpful") { act(post) { try $0.toggleHelpful(thread: $1, post: $2) } }
                }
                if page.canAccept, !post.opening {
                    Button(post.answer ? "not the answer" : "accept") { act(post) { try $0.toggleAnswer(thread: $1, post: $2) } }
                }
            }
            .font(.bbs(.footnote))
            .buttonStyle(.borderless)
            .foregroundStyle(Theme.dim)
        }
        .padding(.leading, CGFloat(min(post.depth, Self.deepest)) * 12)
        .padding(.vertical, 4)
        .bbsRow()
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 4) {
            if let replyTo {
                HStack {
                    Dim("answering @\(replyTo.author)")
                    Button("✕") { self.replyTo = nil }.foregroundStyle(Theme.dim)
                }
            }
            HStack(alignment: .bottom) {
                TextField(replyTo == nil ? "reply to the post" : "reply", text: $draft, axis: .vertical)
                    .lineLimit(1...6)
                    .textFieldStyle(.roundedBorder)
                Button("Send", action: send)
                    .disabled(sending || draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(10)
        .background(Theme.panel)
    }

    private func load() async {
        // Asking for a thread reads it, which changes the counts elsewhere.
        if let loaded = await model.run({ [id] in try $0.thread(id: id) }) {
            let wasUnread = page == nil
            page = loaded
            if wasUnread { await model.refreshHome() }
        }
    }

    private func send() {
        let body = draft
        let parent = replyTo?.id
        sending = true
        Task {
            if await model.run({ [id] in try $0.reply(thread: id, parent: parent, body: body) }) != nil {
                draft = ""
                replyTo = nil
                await load()
            }
            sending = false
        }
    }

    private func act(_ post: Post, _ work: @escaping @Sendable (Client, Int64, Int64) throws -> Void) {
        Task {
            let postID = post.id
            if await model.run({ [id] in try work($0, id, postID) }) != nil { await load() }
        }
    }
}

/// Starting a post on a board.
struct ComposeView: View {
    let board: String
    var draft: Draft?
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var title = ""
    @State private var kind = ThreadKind.discussion
    @State private var text = ""
    @State private var problem: String?
    @State private var sending = false

    var body: some View {
        Form {
            TextField("title", text: $title)
            Picker("kind", selection: $kind) {
                Text("discussion").tag(ThreadKind.discussion)
                Text("question").tag(ThreadKind.question)
                Text("show").tag(ThreadKind.show)
            }
            .pickerStyle(.segmented)
            TextField("what is on your mind? ``` fences code.", text: $text, axis: .vertical)
                .lineLimit(6...16)
            if let problem { Text(problem).foregroundStyle(Theme.amber) }
        }
        .font(.bbs())
        .scrollContentBackground(.hidden)
        .background(Theme.background)
        .inlineTitle("new post in \(board)")
        .toolbar {
            ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            ToolbarItem(placement: .confirmationAction) { Button("Post", action: post).disabled(sending) }
        }
        .onAppear {
            if let draft, title.isEmpty, text.isEmpty { (title, text) = (draft.title, draft.body) }
        }
    }

    private func post() {
        sending = true
        Task {
            do {
                let (board, title, kind, text) = (board, title, kind, text)
                _ = try await model.attempt {
                    try $0.createThread(board: board, title: title, kind: kind, body: text)
                }
                model.changed()
                dismiss()
            } catch {
                problem = error.forMember
            }
            sending = false
        }
    }
}
