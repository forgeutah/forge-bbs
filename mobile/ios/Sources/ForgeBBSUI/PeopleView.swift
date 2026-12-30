import ForgeBBSKit
import SwiftUI

/// The directory: everyone, or whoever matches a skill, name or handle.
struct PeopleView: View {
    @Environment(AppModel.self) private var model
    @State private var query = ""
    @State private var people: People?

    var body: some View {
        List {
            if let people, people.query.isEmpty, !people.learning.isEmpty {
                Dim("You are learning \(people.learning.joined(separator: ", ")): "
                    + "\(people.helpers) can help, \(people.mentors) would mentor.")
                    .bbsRow()
            }
            ForEach(people?.people ?? [], id: \.id) { member in
                NavigationLink(value: Route.person(member.handle)) {
                    VStack(alignment: .leading, spacing: 3) {
                        HStack(spacing: 6) {
                            Text("@" + member.handle).font(.bbs(.body, weight: .semibold))
                            if member.online { Circle().fill(Theme.green).frame(width: 7, height: 7) }
                            Spacer()
                            Dim(member.openTo)
                        }
                        Dim(member.name)
                        if !member.helps.isEmpty {
                            Text(member.helps.joined(separator: ", ")).font(.bbs(.footnote)).foregroundStyle(Theme.cyan)
                        }
                    }
                }
                .bbsRow()
            }
            if let people, people.people.isEmpty {
                Empty("Nobody matches.", "Try a skill, a name or a handle.")
            }
        }
        .bbsList()
        .inlineTitle("people")
        .searchable(text: $query, prompt: "skill, name or handle")
        .typedAsIs()
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                NavigationLink(value: Route.profile) { Text("@" + (model.home?.member.handle ?? "me")) }
            }
        }
        .task(id: Reload(query: query, rev: model.peopleRev)) {
            // Wait for a pause in the typing.
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled else { return }
            let query = query
            if let loaded = await model.run({ try $0.people(query: query) }) { people = loaded }
        }
    }

    private struct Reload: Equatable {
        let query: String
        let rev: Int
    }
}

struct PersonView: View {
    let handle: String
    @Environment(AppModel.self) private var model
    @State private var page: PersonPage?

    var body: some View {
        List {
            if let page {
                let member = page.member
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text("@" + member.handle).font(.bbs(.title3, weight: .bold))
                        if member.online { Dim("· here now") }
                    }
                    Dim(member.name)
                }
                .bbsRow()
                field("can help with", member.helps.joined(separator: ", "))
                field("is learning", member.learning.joined(separator: ", "))
                field("open to", member.openTo)
                field("boards", page.stats.boards.joined(separator: ", "))
                field("lately", "\(page.stats.threads) posts · \(page.stats.posts) messages · \(page.stats.helpful) helpful")
                if page.isMe {
                    NavigationLink(value: Route.profile) { Text("Edit your profile") }.bbsRow()
                }
            }
        }
        .bbsList()
        .inlineTitle("@" + handle)
        .task(id: model.peopleRev) {
            if let loaded = await model.run({ [handle] in try $0.person(handle: handle) }) { page = loaded }
        }
    }

    private func field(_ name: String, _ value: String) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Dim(name)
            Text(value.isEmpty ? "—" : value)
        }
        .bbsRow()
    }
}

/// The member's own profile. `first` is the welcome step a new member sees
/// once: the same form, with a way past it.
struct ProfileForm: View {
    let first: Bool
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var edit = ProfileEdit(
        handle: "", helps: "", learning: "", openMentor: false, openPair: false, openTalk: false
    )
    @State private var loaded = false
    @State private var problem: String?
    @State private var saving = false

    var body: some View {
        Form {
            if first {
                Section {
                    Text("Welcome to forge-bbs.").font(.bbs(.title3, weight: .bold))
                    Dim("Say what you can help with and what you are learning, so people can find you. "
                        + "You are in general already.")
                }
            }
            Section {
                TextField("handle", text: $edit.handle).typedAsIs()
                TextField("can help with: go, sqlite, …", text: $edit.helps).typedAsIs()
                TextField("learning: rust, …", text: $edit.learning).typedAsIs()
            }
            Section {
                Toggle("mentoring", isOn: $edit.openMentor)
                Toggle("pairing", isOn: $edit.openPair)
                Toggle("giving a talk", isOn: $edit.openTalk)
            } header: {
                Dim("open to")
            }
            if let problem { Text(problem).foregroundStyle(Theme.amber) }
            if !first {
                Section {
                    Button("Sign out of this device", role: .destructive) { model.signOut() }
                } footer: {
                    Dim("This forgets you here. To end your session everywhere, sign out at auth.forgeut.dev.")
                }
            }
        }
        .font(.bbs())
        .scrollContentBackground(.hidden)
        .background(Theme.background)
        .inlineTitle(first ? "welcome" : "your profile")
        .toolbar {
            if first {
                ToolbarItem(placement: .cancellationAction) { Button("Skip") { model.skipWelcome() } }
            }
            ToolbarItem(placement: .confirmationAction) { Button("Save", action: save).disabled(saving) }
        }
        .onAppear {
            guard !loaded, let me = model.home?.member else { return }
            loaded = true
            edit = ProfileEdit(
                handle: me.handle,
                helps: me.helps.joined(separator: ", "),
                learning: me.learning.joined(separator: ", "),
                openMentor: me.openMentor, openPair: me.openPair, openTalk: me.openTalk
            )
        }
    }

    private func save() {
        saving = true
        Task {
            do {
                let edit = edit
                _ = try await model.attempt { try $0.saveProfile(profile: edit) }
                if first {
                    await model.finishedWelcome()
                } else {
                    await model.refreshHome()
                    dismiss()
                }
            } catch {
                problem = error.forMember
            }
            saving = false
        }
    }
}
