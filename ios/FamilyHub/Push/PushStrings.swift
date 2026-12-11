import Foundation

// The words of notifications and calls: the permission screen, Семья → «Уведомления и звонки», the call screen. The
// table is `Push.xcstrings`; the alerts' fallback words (`PUSH_TITLE`, `PUSH_BODY`) are in `Localizable`, where an
// alert's `loc-key` looks them up. The test alert's own words are read in `AlertWords` (shared with the extension).

extension CallWords {
    /// The iPhone's words on the call screen.
    static func app() -> CallWords {
        CallWords(testHandle: String(localized: L.Push.testCall), testSpeech: String(localized: L.Push.testCallSpeech))
    }
}

extension L {
    /// Notifications and calls (table `Push`).
    enum Push {
        static var title: LocalizedStringResource {
            .init("push.title", defaultValue: "Notifications and calls", table: "Push",
                  comment: "Title of the permission screen, of the row in Family and of its page: notifications and phone-like calls from the family's services.")
        }

        static var promptText: LocalizedStringResource {
            .init("push.prompt.text",
                  defaultValue: "Your family's services can send you notifications and call you when it matters, for example to read a reminder aloud.",
                  table: "Push",
                  comment: "The permission screen's one sentence, under «Notifications and calls».")
        }

        static var promptFooter: LocalizedStringResource {
            .init("push.prompt.footer", defaultValue: "You can change this any time in Family → Notifications and calls.",
                  table: "Push",
                  comment: "Small print at the bottom of the permission screen. «Family» is the app's tab, «Notifications and calls» its row.")
        }

        static var allow: LocalizedStringResource {
            .init("push.prompt.allow", defaultValue: "Allow", table: "Push",
                  comment: "The permission screen's main button: asks the system for notifications and registers this iPhone. Short.")
        }

        static var notNow: LocalizedStringResource {
            .init("push.prompt.notnow", defaultValue: "Not Now", table: "Push",
                  comment: "The permission screen's second button: registers nothing. Short, as iOS says it.")
        }

        // MARK: The page

        static var services: LocalizedStringResource {
            .init("push.services", defaultValue: "Services", table: "Push",
                  comment: "Section header on «Notifications and calls»: the family's services that notify or call.")
        }

        static var servicesFooter: LocalizedStringResource {
            .init("push.services.footer",
                  defaultValue: "Turn off what you don't want from a service. Your choice is kept on the hub, for all your devices.",
                  table: "Push",
                  comment: "Footer under the services' switches on «Notifications and calls».")
        }

        static var servicesNone: LocalizedStringResource {
            .init("push.services.none", defaultValue: "No service sends notifications or calls yet.", table: "Push",
                  comment: "In place of the services' switches when no service of the family notifies.")
        }

        static var alerts: LocalizedStringResource {
            .init("push.alerts", defaultValue: "Notifications", table: "Push",
                  comment: "A service's switch: its notifications (banners). Short.")
        }

        static var calls: LocalizedStringResource {
            .init("push.calls", defaultValue: "Calls", table: "Push",
                  comment: "A service's switch: its calls (the phone rings and reads a text aloud). Short.")
        }

        static var confirms: LocalizedStringResource {
            .init("push.confirms", defaultValue: "Confirmation Requests", table: "Push",
                  comment: "A service's switch: notifications that ask the person to approve something with Face ID. Short.")
        }

        static var confirmsHint: LocalizedStringResource {
            .init("push.confirms.hint", defaultValue: "When off, requests still wait in the app, without a notification.",
                  table: "Push",
                  comment: "Under the «Confirmation Requests» switch: turning it off silences the notifications only; the requests can still be opened in the app until they expire.")
        }

        static var devices: LocalizedStringResource {
            .init("push.devices", defaultValue: "My devices", table: "Push",
                  comment: "Section header on «Notifications and calls»: the person's iPhones and watches that get them.")
        }

        static var devicesNone: LocalizedStringResource {
            .init("push.devices.none", defaultValue: "No device of yours gets notifications from this hub.",
                  table: "Push", comment: "In place of the device list when the person has no device on this hub.")
        }

        static var thisDevice: LocalizedStringResource {
            .init("push.device.this", defaultValue: "This device", table: "Push",
                  comment: "Marks this iPhone in the device list, in the accent colour. Short.")
        }

        static func lastActive(_ time: String) -> LocalizedStringResource {
            .init("push.device.active", defaultValue: "last active \(time)", table: "Push",
                  comment: "A device's row subtitle: when the hub last sent it something or heard from it. Placeholder: a relative time such as \"2 hours ago\".")
        }

        static var ring: LocalizedStringResource {
            .init("push.device.ring", defaultValue: "Ring this device", table: "Push",
                  comment: "A device's switch: calls ring on it.")
        }

        static var remove: LocalizedStringResource {
            .init("push.device.remove", defaultValue: "Remove", table: "Push",
                  comment: "Button that removes a device from the hub, so it gets nothing more. Short.")
        }

        static var removeConfirm: LocalizedStringResource {
            .init("push.device.remove.confirm", defaultValue: "Remove this device?", table: "Push",
                  comment: "Dialog title before removing a device.")
        }

        static var removeText: LocalizedStringResource {
            .init("push.device.remove.text", defaultValue: "It will no longer get notifications and calls from this hub.",
                  table: "Push", comment: "Dialog text before removing a device.")
        }

        static var removed: LocalizedStringResource {
            .init("push.device.removed", defaultValue: "Device removed", table: "Push",
                  comment: "Capsule after a device was removed. Short.")
        }

        static var testCall: LocalizedStringResource {
            .init("push.test.call", defaultValue: "Test call", table: "Push",
                  comment: "Button that has the hub call this iPhone as a test; also what the ringing screen shows under «Family Hub» for that call. Short.")
        }

        static var testAlert: LocalizedStringResource {
            .init("push.test.alert", defaultValue: "Test notification", table: "Push",
                  comment: "Button on «Notifications and calls» that has the hub send a test notification to this iPhone; also the title of that notification.")
        }

        static var testCallSent: LocalizedStringResource {
            .init("push.test.call.sent", defaultValue: "Test call on its way", table: "Push",
                  comment: "Capsule after asking the hub for a test call. Short.")
        }

        static var testAlertSent: LocalizedStringResource {
            .init("push.test.alert.sent", defaultValue: "Test notification on its way", table: "Push",
                  comment: "Capsule after asking the hub for a test notification. Short.")
        }

        static var testCallSpeech: LocalizedStringResource {
            .init("push.test.call.speech", defaultValue: "This is a test call from Family Hub. Calls reach this iPhone.",
                  table: "Push", comment: "Read aloud when the person answers a test call.")
        }

        static var thisPhoneOn: LocalizedStringResource {
            .init("push.thisphone.on", defaultValue: "Get them on this iPhone", table: "Push",
                  comment: "Row that registers this iPhone for the hub's notifications and calls (after «Not Now», or after it was removed).")
        }

        static var thisPhoneOff: LocalizedStringResource {
            .init("push.thisphone.off", defaultValue: "This iPhone gets no notifications or calls from this hub.",
                  table: "Push", comment: "Footer under «Get them on this iPhone».")
        }

        static var watchOn: LocalizedStringResource {
            .init("push.watch.on", defaultValue: "Get calls on Apple Watch", table: "Push",
                  comment: "Row that registers the person's Apple Watch for the hub's calls again, after its device was removed on this page.")
        }

        static var watchOff: LocalizedStringResource {
            .init("push.watch.off", defaultValue: "Your Apple Watch gets no calls from this hub.", table: "Push",
                  comment: "Footer under «Get calls on Apple Watch».")
        }

        static var systemOff: LocalizedStringResource {
            .init("push.system.off", defaultValue: "Notifications are off in Settings", table: "Push",
                  comment: "Row shown when iOS doesn't let the app show notifications; a tap opens the app's notification settings.")
        }

        static var systemOffFooter: LocalizedStringResource {
            .init("push.system.off.footer",
                  defaultValue: "Calls still ring. To see notifications, turn them on in Settings.", table: "Push",
                  comment: "Footer under «Notifications are off in Settings».")
        }

        static var hubOff: LocalizedStringResource {
            .init("push.hub.off", defaultValue: "This hub doesn't send notifications or calls.", table: "Push",
                  comment: "In place of the page's content when the hub sends no pushes.")
        }

        static var stepUpDevices: LocalizedStringResource {
            .init("push.stepup.devices", defaultValue: "change your devices", table: "Push",
                  comment: "Completes «To …, confirm with Face ID»: removing a device or switching its ring. Lowercase.")
        }

        static var stepUpSwitches: LocalizedStringResource {
            .init("push.stepup.switches", defaultValue: "change your notifications", table: "Push",
                  comment: "Completes «To …, confirm with Face ID»: a service's switch. Lowercase.")
        }
    }
}
