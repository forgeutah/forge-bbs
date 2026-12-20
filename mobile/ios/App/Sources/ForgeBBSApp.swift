import ForgeBBSUI
import SwiftUI

// The whole app is in the ForgeBBS package next door (../Package.swift),
// where it can be built and tested without Xcode. This is only the way in.
@main
struct ForgeBBSApp: App {
    var body: some Scene {
        WindowGroup {
            RootView()
        }
    }
}
