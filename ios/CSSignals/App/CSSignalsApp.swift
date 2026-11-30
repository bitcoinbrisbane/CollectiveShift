import SwiftUI

@main
struct CSSignalsApp: App {
    @State private var api = APIClient()

    init() {
        Appearance.configure()
    }

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(api)
                .preferredColorScheme(.dark)
                .tint(Theme.accent)
        }
    }
}

// UIKit appearance for the pieces SwiftUI doesn't theme directly.
enum Appearance {
    static func configure() {
        let nav = UINavigationBarAppearance()
        nav.configureWithOpaqueBackground()
        nav.backgroundColor = UIColor(Theme.ground)
        nav.shadowColor = .clear
        nav.titleTextAttributes = [
            .font: UIFont(name: "SpaceGrotesk-Medium", size: 17) ?? .boldSystemFont(ofSize: 17),
            .foregroundColor: UIColor(Theme.text),
        ]
        nav.largeTitleTextAttributes = [
            .font: UIFont(name: "SpaceGrotesk-Bold", size: 32) ?? .boldSystemFont(ofSize: 32),
            .foregroundColor: UIColor(Theme.text),
        ]
        UINavigationBar.appearance().standardAppearance = nav
        UINavigationBar.appearance().scrollEdgeAppearance = nav

        let tab = UITabBarAppearance()
        tab.configureWithOpaqueBackground()
        tab.backgroundColor = UIColor(Theme.ground)
        tab.shadowColor = UIColor(Theme.border)
        UITabBar.appearance().standardAppearance = tab
        UITabBar.appearance().scrollEdgeAppearance = tab
    }
}
