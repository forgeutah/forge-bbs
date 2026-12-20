import ForgeBBSKit
import SwiftUI

/// The whole app: put this in a WindowGroup.
public struct RootView: View {
    @State private var model = AppModel()
    @Environment(\.scenePhase) private var scenePhase

    public init() {}

    public var body: some View {
        Group {
            switch model.phase {
            case .launching:
                ProgressView().tint(Theme.ember)
            case .unreachable(let problem):
                VStack(spacing: 16) {
                    Text(problem).multilineTextAlignment(.center)
                    Button("Try again") { Task { await model.retry() } }
                        .buttonStyle(.borderedProminent)
                    Button("Sign in again") { model.signOut() }
                }
                .padding(24)
            case .signedOut:
                SignInView()
            case .welcome:
                NavigationStack { ProfileForm(first: true) }
            case .ready:
                Tabs()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Theme.background)
        .foregroundStyle(Theme.text)
        .font(.bbs())
        .tint(Theme.ember)
        .preferredColorScheme(.dark)
        .environment(model)
        .task { await model.start() }
        .onChange(of: scenePhase) { _, phase in
            model.setActive(phase == .active)
        }
        .alert("forge-bbs", isPresented: .constant(model.problem != nil)) {
            Button("OK") { model.problem = nil }
        } message: {
            Text(model.problem ?? "")
        }
    }
}

/// Where a tap can lead. Every tab's stack understands all of them, so an
/// @handle in a post opens the person from anywhere.
enum Route: Hashable {
    case boards
    case notifications
    case board(String)
    case thread(Int64)
    case person(String)
    case profile
}

extension View {
    func bbsDestinations() -> some View {
        navigationDestination(for: Route.self) { route in
            switch route {
            case .boards: BoardsView()
            case .notifications: NotificationsView()
            case .board(let slug): BoardView(slug: slug)
            case .thread(let id): ThreadView(id: id)
            case .person(let handle): PersonView(handle: handle)
            case .profile: ProfileForm(first: false)
            }
        }
    }
}

private struct Tabs: View {
    @Environment(AppModel.self) private var model

    var body: some View {
        TabView {
            NavigationStack { PostsView().bbsDestinations() }
                .tabItem { Label("Posts", systemImage: "text.bubble") }
                .badge(Int(model.home?.noteUnread ?? 0))
            NavigationStack { RoomsView().bbsDestinations() }
                .tabItem { Label("Chat", systemImage: "bolt.horizontal") }
            NavigationStack { PeopleView().bbsDestinations() }
                .tabItem { Label("People", systemImage: "person.2") }
        }
    }
}
