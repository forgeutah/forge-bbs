import ForgeBBSKit
import SwiftUI

/// The member's rooms: the lobby, and one for each board they have joined.
struct RoomsView: View {
    @Environment(AppModel.self) private var model
    @State private var rooms: Rooms?

    var body: some View {
        List {
            Section {
                ForEach(rooms?.rooms ?? [], id: \.key) { room in
                    NavigationLink { RoomView(room: room) } label: { Text("# " + room.label) }
                        .bbsRow()
                }
            } footer: {
                Dim("Rooms come with boards. Chat is kept for seven days.")
            }
            if let online = rooms?.online, !online.isEmpty {
                Section {
                    ForEach(online, id: \.self) { handle in
                        NavigationLink(value: Route.person(handle)) {
                            Text("@" + handle).foregroundStyle(Theme.green)
                        }
                        .bbsRow()
                    }
                } header: {
                    Dim("here now")
                }
            }
        }
        .bbsList()
        .inlineTitle("chat")
        // Joining a board adds a room; someone arriving changes who is here.
        .task(id: model.threadsRev &+ model.peopleRev) {
            if let loaded = await model.run({ try $0.rooms() }) { rooms = loaded }
        }
    }
}

struct RoomView: View {
    let room: Room
    @Environment(AppModel.self) private var model
    @State private var messages: [ChatMessage] = []
    @State private var draft = ""
    @State private var sending = false
    /// Picking messages to make a post from.
    @State private var picking = false
    @State private var picked: Set<Int64> = []
    @State private var postDraft: Draft?

    var body: some View {
        ScrollViewReader { scroll in
            List(messages, id: \.id) { message in
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    if picking {
                        Image(systemName: picked.contains(message.id) ? "checkmark.circle.fill" : "circle")
                            .foregroundStyle(Theme.ember)
                    }
                    (Text("@" + message.author + " ")
                        .foregroundColor(message.mine ? Theme.dim : Theme.ember)
                        + Text(attributed(message.spans)))
                    Spacer(minLength: 6)
                    Dim(message.createdAt.ago)
                }
                .contentShape(Rectangle())
                .onTapGesture {
                    guard picking else { return }
                    picked.formSymmetricDifference([message.id])
                }
                .id(message.id)
                .bbsRow()
            }
            .bbsList()
            .onChange(of: messages.last?.id) { _, last in
                if let last { withAnimation { scroll.scrollTo(last, anchor: .bottom) } }
            }
        }
        .inlineTitle("# " + room.label)
        .safeAreaInset(edge: .bottom) {
            HStack {
                TextField("say something in \(room.label)", text: $draft)
                    .textFieldStyle(.roundedBorder)
                    .onSubmit(send)
                Button("Send", action: send)
                    .disabled(sending || draft.trimmingCharacters(in: .whitespaces).isEmpty)
            }
            .padding(10)
            .background(Theme.panel)
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                if picking {
                    Button("Make a post", action: makePost).disabled(picked.isEmpty)
                } else {
                    Button("Select") { picking = true }
                }
            }
            if picking {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { (picking, picked) = (false, []) }
                }
            }
        }
        .sheet(item: $postDraft) { draft in
            NavigationStack { ComposeView(board: draft.board, draft: draft) }
        }
        .task(id: model.chatRev[room.key, default: 0]) { await load() }
    }

    /// Loads the room, or once it is loaded only what is newer.
    private func load() async {
        let (name, after) = (room.name, messages.last?.id)
        guard let chat = await model.run({ try $0.chat(room: name, after: after) }) else { return }
        add(chat.messages)
    }

    private func add(_ new: [ChatMessage]) {
        let have = Set(messages.map(\.id))
        messages.append(contentsOf: new.filter { !have.contains($0.id) })
        messages.sort { $0.id < $1.id }
    }

    private func send() {
        let (name, body) = (room.name, draft)
        guard !body.trimmingCharacters(in: .whitespaces).isEmpty else { return }
        sending = true
        Task {
            if let sent = await model.run({ try $0.say(room: name, body: body) }) {
                draft = ""
                add([sent])
            }
            sending = false
        }
    }

    private func makePost() {
        let (name, ids) = (room.name, Array(picked))
        Task {
            if let made = await model.run({ try $0.chatDraft(room: name, messages: ids) }) {
                (picking, picked) = (false, [])
                postDraft = made
            }
        }
    }
}

extension Draft: Identifiable {
    public var id: String { board + "\n" + title }
}
