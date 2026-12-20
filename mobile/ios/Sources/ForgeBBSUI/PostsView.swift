import ForgeBBSKit
import SwiftUI

/// One thread in a list.
struct ThreadRow: View {
    let thread: ThreadSummary
    /// Whether to say which board it is on: yes in the feed, no on a board.
    var withBoard = false

    var body: some View {
        NavigationLink(value: Route.thread(thread.id)) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text(glyph).foregroundStyle(colour).frame(width: 14)
                VStack(alignment: .leading, spacing: 3) {
                    Text(thread.title)
                        .font(.bbs(.body, weight: thread.unread ? .bold : .regular))
                    Dim((withBoard ? thread.board + " · " : "") + thread.meta)
                }
                Spacer(minLength: 8)
                Dim(thread.createdAt.ago)
            }
        }
        .bbsRow()
    }

    private var glyph: String {
        switch thread.mark {
        case .new: "●"
        case .answered: "✓"
        case .question: "?"
        case .show: "★"
        case .plain: "·"
        }
    }

    private var colour: Color {
        switch thread.mark {
        case .new: Theme.ember
        case .answered: Theme.green
        case .question: Theme.amber
        case .show: Theme.cyan
        case .plain: Theme.dim
        }
    }
}

/// The first tab: notifications, the member's boards, and their feed.
struct PostsView: View {
    @Environment(AppModel.self) private var model
    @State private var boards: [Board] = []
    @State private var feed: [ThreadSummary]?

    var body: some View {
        List {
            Section {
                NavigationLink(value: Route.notifications) {
                    HStack {
                        Text("notifications")
                        Spacer()
                        if let n = model.home?.noteUnread, n > 0 {
                            Text("\(n) new").foregroundStyle(Theme.ember)
                        }
                    }
                }
                .bbsRow()
            }
            Section {
                ForEach(boards.filter(\.joined), id: \.id) { board in
                    NavigationLink(value: Route.board(board.slug)) {
                        HStack {
                            Text(board.slug)
                            Spacer()
                            if board.unread > 0 { Text("\(board.unread)").foregroundStyle(Theme.ember) }
                        }
                    }
                    .bbsRow()
                }
                NavigationLink(value: Route.boards) { Text("all boards…").foregroundStyle(Theme.dim) }
                    .bbsRow()
            } header: {
                Dim("your boards")
            }
            Section {
                if let feed, feed.isEmpty {
                    Empty("Nothing on your boards yet.", "See every board and join more.")
                }
                ForEach(feed ?? [], id: \.id) { ThreadRow(thread: $0, withBoard: true) }
            } header: {
                Dim("your feed")
            }
        }
        .bbsList()
        .inlineTitle("posts")
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    Button("Mark my feed read") { markRead(.feed) }
                    Button("Mark every board read") { markRead(.all) }
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
            }
            ToolbarItem(placement: .navigation) { Presence() }
        }
        .task(id: model.threadsRev) { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        let loaded = await model.run { (try $0.boards(), try $0.feed()) }
        if let loaded { (boards, feed) = loaded }
    }

    private func markRead(_ scope: ReadScope) {
        Task {
            if await model.run({ try $0.markRead(scope: scope) }) != nil { model.changed() }
        }
    }
}

/// How many members are here, and whether this app can tell.
struct Presence: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        HStack(spacing: 5) {
            Circle()
                .fill(model.live == .live ? Theme.green : Theme.amber)
                .frame(width: 7, height: 7)
            Dim(model.live == .live ? "\(model.home?.online ?? 0) here" : "reconnecting")
        }
    }
}

struct NotificationsView: View {
    @Environment(AppModel.self) private var model
    @State private var notes: Notices?

    var body: some View {
        List {
            if let notes, notes.rows.isEmpty {
                Empty("Nothing for you yet.", "Replies to what you write, and @mentions, show up here.")
            }
            let rows = notes?.rows ?? []
            ForEach(Array(rows.enumerated()), id: \.element.threadId) { index, row in
                // The rows come grouped by board: say the board when it changes.
                if index == 0 || rows[index - 1].board != row.board {
                    Dim(row.board).bbsRow()
                }
                NavigationLink(value: Route.thread(row.threadId)) {
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        Text(row.unread > 0 ? "●" : "·")
                            .foregroundStyle(row.unread > 0 ? Theme.ember : Theme.dim)
                            .frame(width: 14)
                        VStack(alignment: .leading, spacing: 3) {
                            Text(row.title).font(.bbs(.body, weight: row.unread > 0 ? .bold : .regular))
                            Dim(row.summary)
                        }
                        Spacer(minLength: 8)
                        Dim(row.at.ago)
                    }
                }
                .bbsRow()
            }
        }
        .bbsList()
        .inlineTitle("notifications")
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button("Mark read") {
                    Task {
                        if await model.run({ try $0.markRead(scope: .notifications) }) != nil { model.changed() }
                    }
                }
                .disabled((notes?.unread ?? 0) == 0)
            }
        }
        .task(id: model.threadsRev) {
            if let loaded = await model.run({ try $0.notifications() }) { notes = loaded }
        }
    }
}

/// Every board, with a switch to join or leave it.
struct BoardsView: View {
    @Environment(AppModel.self) private var model
    @State private var boards: [Board] = []

    var body: some View {
        List(boards, id: \.id) { board in
            HStack(alignment: .top) {
                NavigationLink(value: Route.board(board.slug)) {
                    VStack(alignment: .leading, spacing: 3) {
                        Text(board.slug).font(.bbs(.body, weight: .semibold))
                        Dim(board.about)
                        Dim("\(board.members) \(board.members == 1 ? "member" : "members")")
                    }
                }
                Toggle("joined", isOn: Binding(
                    get: { board.joined },
                    set: { join(board, $0) }
                ))
                .labelsHidden()
            }
            .bbsRow()
        }
        .bbsList()
        .inlineTitle("boards")
        .task(id: model.threadsRev) {
            if let loaded = await model.run({ try $0.boards() }) { boards = loaded }
        }
    }

    private func join(_ board: Board, _ joined: Bool) {
        Task {
            let slug = board.slug
            if await model.run({ try $0.setJoined(slug: slug, joined: joined) }) != nil { model.changed() }
        }
    }
}

struct BoardView: View {
    let slug: String
    @Environment(AppModel.self) private var model
    @State private var page: BoardPage?
    @State private var composing = false

    var body: some View {
        List {
            if let page {
                Dim(page.board.about).bbsRow()
                if page.threads.isEmpty { Empty("No posts here yet.", "Start the first one.") }
                ForEach(page.threads, id: \.id) { ThreadRow(thread: $0) }
            }
        }
        .bbsList()
        .inlineTitle(slug)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button { composing = true } label: { Image(systemName: "square.and.pencil") }
            }
            ToolbarItem(placement: .secondaryAction) {
                Button("Mark read") {
                    Task {
                        if await model.run({ try $0.markRead(scope: .board(slug: slug)) }) != nil { model.changed() }
                    }
                }
            }
            if let board = page?.board {
                ToolbarItem(placement: .secondaryAction) {
                    Button(board.joined ? "Leave \(slug)" : "Join \(slug)") {
                        Task {
                            let joined = !board.joined
                            if await model.run({ try $0.setJoined(slug: slug, joined: joined) }) != nil {
                                model.changed()
                            }
                        }
                    }
                }
            }
        }
        .sheet(isPresented: $composing) {
            NavigationStack { ComposeView(board: slug) }
        }
        .task(id: model.threadsRev) {
            if let loaded = await model.run({ try $0.board(slug: slug) }) { page = loaded }
        }
    }
}
