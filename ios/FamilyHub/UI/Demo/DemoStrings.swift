import Foundation

// The words of the demo (ios/README.md, "The demo"): the welcome button, the «Demo» badge and its menu, and the one
// sentence each thing the demo cannot do says. Table `Demo`.

extension L {
    enum Demo {
        static var start: LocalizedStringResource {
            .init("demo.start", defaultValue: "Try the demo", table: "Demo",
                  comment: "Welcome screen, plain button under the real ways in: opens the app on a sample family, with no hub needed. Short.")
        }

        static var badge: LocalizedStringResource {
            .init("demo.badge", defaultValue: "Demo", table: "Demo",
                  comment: "A small badge in the top bar of every tab while the demo runs; tapping it offers to leave the demo. One short word.")
        }

        static var badgeLabel: LocalizedStringResource {
            .init("demo.badge.label", defaultValue: "Demo mode", table: "Demo",
                  comment: "VoiceOver label of the Demo badge in the top bar.")
        }

        static var badgeHint: LocalizedStringResource {
            .init("demo.badge.hint", defaultValue: "Shows how to leave the demo", table: "Demo",
                  comment: "VoiceOver hint of the Demo badge: it opens a menu with the way out.")
        }

        static var note: LocalizedStringResource {
            .init("demo.note", defaultValue: "Sample data. Nothing leaves this iPhone.", table: "Demo",
                  comment: "Heading of the menu the Demo badge opens: what the demo is.")
        }

        static var leave: LocalizedStringResource {
            .init("demo.leave", defaultValue: "Leave the demo", table: "Demo",
                  comment: "Menu item of the Demo badge: ends the demo and goes back to the welcome screen.")
        }

        static var cantClaude: LocalizedStringResource {
            .init("demo.cant.claude", defaultValue: "The demo can't connect Claude. With your own hub, this button opens Claude.", table: "Demo",
                  comment: "A short note in a capsule when someone taps «Connect in Claude» in the demo. Claude is a product name: keep it.")
        }

        static var cantNotify: LocalizedStringResource {
            .init("demo.cant.notify", defaultValue: "The demo sends no real notifications or calls.", table: "Demo",
                  comment: "A short note in a capsule when someone taps a test notification or a test call in the demo.")
        }

        static var cantOpenLink: LocalizedStringResource {
            .init("demo.cant.link", defaultValue: "The demo doesn't open links.", table: "Demo",
                  comment: "A short note in a capsule when someone taps a link or «Open the hub's website» in the demo.")
        }

        static var refusalTitle: LocalizedStringResource {
            .init("demo.refusal.title", defaultValue: "This isn't available in the demo", table: "Demo",
                  comment: "Shown instead of a form or action the demo does not have: what is missing. Short, a statement.")
        }

        static var refusalText: LocalizedStringResource {
            .init("demo.refusal.text", defaultValue: "Passwords are stored only on a real iPhone connected to a hub.", table: "Demo",
                  comment: "The one line under the title of the demo's refusal: why the demo cannot do it. The demo's module here is the password vault; «hub» is the Family Hub server.")
        }

        static var refusalOK: LocalizedStringResource {
            .init("demo.refusal.ok", defaultValue: "Got it", table: "Demo",
                  comment: "The only button of the demo's refusal: closes it. One or two words, like «Got it».")
        }

        static var cantAddHub: LocalizedStringResource {
            .init("demo.cant.add", defaultValue: "To add your own hub, leave the demo first.", table: "Demo",
                  comment: "A short note in a capsule when someone taps «Add a hub» in the demo.")
        }
    }
}
