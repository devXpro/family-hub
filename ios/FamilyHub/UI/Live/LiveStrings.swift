import Foundation

// The words of the native screen viewer (mockups FORKS.md, Part L), in their own table `Live.xcstrings`. The page's
// title and address and the words that asked for the screen are the module's text and are never translated here.

extension L {
    /// The screen viewer's words.
    enum Live {}
}

extension L.Live {
    static var connecting: LocalizedStringResource {
        .init("ios.live.connecting", defaultValue: "Connecting…", table: "Live",
              comment: "The screen viewer (a module's live screen, e.g. the assistant's browser): the grey state pill under the page title, and the words in the empty frame before the first picture arrives. Short.")
    }

    static var connected: LocalizedStringResource {
        .init("ios.live.connected", defaultValue: "Connected", table: "Live",
              comment: "The screen viewer: the green state pill under the page title while the screen is connected. One or two words.")
    }

    static var field: LocalizedStringResource {
        .init("ios.live.field", defaultValue: "Text for the page…", table: "Live",
              comment: "The screen viewer: the accessibility label of the hidden text field that holds the phone's keyboard while the person types into a field of the web page on the screen (each letter goes to the page at once).")
    }

    static var stick: LocalizedStringResource {
        .init("ios.live.stick", defaultValue: "Scroll the page", table: "Live",
              comment: "The screen viewer: the accessibility label of the small round joystick in a corner of the page's picture: pulling its knob scrolls the web page in that direction. VoiceOver offers four actions on it (up, down, left, right). Short.")
    }

    static var stickUp: LocalizedStringResource {
        .init("ios.live.stick.up", defaultValue: "Up", table: "Live",
              comment: "The screen viewer: a VoiceOver action of the scroll joystick (ios.live.stick) that scrolls the web page up. One or two words.")
    }

    static var stickDown: LocalizedStringResource {
        .init("ios.live.stick.down", defaultValue: "Down", table: "Live",
              comment: "The screen viewer: a VoiceOver action of the scroll joystick (ios.live.stick) that scrolls the web page down. One or two words.")
    }

    static var stickLeft: LocalizedStringResource {
        .init("ios.live.stick.left", defaultValue: "Left", table: "Live",
              comment: "The screen viewer: a VoiceOver action of the scroll joystick (ios.live.stick) that scrolls the web page to the left. One or two words.")
    }

    static var stickRight: LocalizedStringResource {
        .init("ios.live.stick.right", defaultValue: "Right", table: "Live",
              comment: "The screen viewer: a VoiceOver action of the scroll joystick (ios.live.stick) that scrolls the web page to the right. One or two words.")
    }

    static var keyboard: LocalizedStringResource {
        .init("ios.live.keyboard", defaultValue: "Keyboard", table: "Live",
              comment: "The screen viewer: the accessibility label of the round keyboard button above the scroll joystick, which raises the phone's keyboard to type into the web page. One word.")
    }

    static var keysTab: LocalizedStringResource {
        .init("ios.live.keys.tab", defaultValue: "Tab", table: "Live",
              comment: "The screen viewer: the button on the row above the phone's keyboard (next to an arrow-to-line glyph) that presses the Tab key on the web page, moving to its next field. The key's name: keep it short.")
    }

    static var keysHide: LocalizedStringResource {
        .init("ios.live.keys.hide", defaultValue: "Hide", table: "Live",
              comment: "The screen viewer: the button on the row above the phone's keyboard (a down chevron after it) that lowers the keyboard; the web page's field keeps its focus. One short verb.")
    }

    static var done: LocalizedStringResource {
        .init("ios.live.done", defaultValue: "Done", table: "Live",
              comment: "The screen viewer: the filled button at the top that tells the assistant the person is finished (the captcha solved, the code typed). The «You’re in control» line quotes it (ios.live.youControl): keep both the same.")
    }

    static var close: LocalizedStringResource {
        .init("ios.live.close", defaultValue: "Close", table: "Live",
              comment: "The screen viewer: the ✕ button's accessibility label, and the button that closes the viewer once the screen is over.")
    }

    static var replacedTitle: LocalizedStringResource {
        .init("ios.live.replaced.title", defaultValue: "Opened on another device", table: "Live",
              comment: "The screen viewer: title of the card when the same screen was opened on another device of the person (only one device may show it).")
    }

    static var replacedText: LocalizedStringResource {
        .init("ios.live.replaced.text", defaultValue: "The screen opens on one device at a time.", table: "Live",
              comment: "The screen viewer: under the title «Opened on another device».")
    }

    static var openHere: LocalizedStringResource {
        .init("ios.live.openHere", defaultValue: "Open here", table: "Live",
              comment: "The screen viewer: the filled button on the «Opened on another device» card that takes the screen back to this iPhone.")
    }

    static var doneTitle: LocalizedStringResource {
        .init("ios.live.done.title", defaultValue: "Done", table: "Live",
              comment: "The screen viewer: title of the card after the person tapped «Done» (a green check above it).")
    }

    static var doneText: LocalizedStringResource {
        .init("ios.live.done.text", defaultValue: "Your assistant carries on.", table: "Live",
              comment: "The screen viewer: under the title «Done»: the assistant goes on with the task.")
    }

    static var endedTitle: LocalizedStringResource {
        .init("ios.live.ended.title", defaultValue: "Screen closed", table: "Live",
              comment: "The screen viewer: title of the card when the module closed the screen before the person tapped «Done».")
    }

    static var endedText: LocalizedStringResource {
        .init("ios.live.ended.text", defaultValue: "Your assistant managed by itself.", table: "Live",
              comment: "The screen viewer: under the title «Screen closed»: the assistant did it without the person.")
    }

    static var endedIdleText: LocalizedStringResource {
        .init("ios.live.ended.idle", defaultValue: "Nothing happened for a while. Open the screen again if you still need it.",
              table: "Live",
              comment: "The screen viewer: under the title «Screen closed» when the module closed the person's own screen because nobody used it for a while (the person opens it again from the module's tab).")
    }

    static var goneText: LocalizedStringResource {
        .init("ios.live.ended.gone", defaultValue: "This screen has already closed. Open it again if you still need it.",
              table: "Live",
              comment: "The screen viewer: under the title «Screen closed» when the person opened their own screen just after it had closed (e.g. from a notification or the module's tab). There is no button to reopen it on the card: the person opens it again from the module's tab.")
    }

    static var expiredTitle: LocalizedStringResource {
        .init("ios.live.expired.title", defaultValue: "Time’s up", table: "Live",
              comment: "The screen viewer: title of the card when the screen's time ran out.")
    }

    static var expiredText: LocalizedStringResource {
        .init("ios.live.expired.text", defaultValue: "If you still need it, ask your assistant again.", table: "Live",
              comment: "The screen viewer: under the title «Time's up» (the screen's time ran out).")
    }

    static var idleTitle: LocalizedStringResource {
        .init("ios.live.idle.title", defaultValue: "Screen closed", table: "Live",
              comment: "The screen viewer: title of the card when the screen closed because nothing happened for two minutes (it can be opened again).")
    }

    static var idleText: LocalizedStringResource {
        .init("ios.live.idle.text", defaultValue: "Two minutes without any action. Open it again if you still need it.",
              table: "Live",
              comment: "The screen viewer: under the title «Screen closed» when nothing happened on the screen for two minutes.")
    }

    static var openAgain: LocalizedStringResource {
        .init("ios.live.openAgain", defaultValue: "Open again", table: "Live",
              comment: "The screen viewer: the card's one button that opens the screen again after it closed for two idle minutes.")
    }

    static var noAccess: LocalizedStringResource {
        .init("ios.live.noAccess", defaultValue: "No access", table: "Live",
              comment: "The screen viewer: title of the card when this person may not open the screen (no longer allowed, or the screen is not theirs).")
    }

    static var noAccessText: LocalizedStringResource {
        .init("ios.live.noAccess.text", defaultValue: "You don’t have access to this screen.",
              table: "Live",
              comment: "The screen viewer: under the title «No access»: this person may not open the screen (e.g. no longer allowed to use the module). Neutral: it does not say whose screen it is.")
    }

    static func unavailable(_ module: String) -> LocalizedStringResource {
        .init("ios.live.unavailable", defaultValue: "\(module) isn’t answering", table: "Live",
              comment: "The screen viewer: title of the card when the module behind the screen does not answer. The placeholder is the module's name as the family sees it, e.g. «Browser»; keep it as it is.")
    }

    static var unavailableText: LocalizedStringResource {
        .init("ios.live.unavailable.text",
              defaultValue: "Try again in a minute. If that doesn’t help, tell your administrator.", table: "Live",
              comment: "The screen viewer: under the title «… isn't answering» (the module behind the screen does not answer).")
    }

    static var retry: LocalizedStringResource {
        .init("ios.live.retry", defaultValue: "Try again", table: "Live",
              comment: "The screen viewer: the card's one button that tries to open the screen again when the module did not answer.")
    }

    static var watching: LocalizedStringResource {
        .init("ios.live.watching", defaultValue: "Your assistant is working — you’re watching", table: "Live",
              comment: "The screen viewer in watch mode: the strip under the page's picture. The assistant keeps working on the page and the person only watches (taps and typing don't reach the page). Short, one line if possible.")
    }

    static var take: LocalizedStringResource {
        .init("ios.live.take", defaultValue: "Take control", table: "Live",
              comment: "The screen viewer in watch mode: the filled button in the strip that lets the person tap and type on the page themself (the assistant pauses). Short.")
    }

    static var handoff: LocalizedStringResource {
        .init("ios.live.handoff", defaultValue: "Your assistant asks you to step in", table: "Live",
              comment: "The screen viewer: the line above the hint when the assistant, working while the person watched, asked the person to act on the page themself (e.g. a captcha). The assistant's own words come in a notification.")
    }

    static var youControl: LocalizedStringResource {
        .init("ios.live.youControl", defaultValue: "You’re in control: your assistant waits until you tap Done.",
              table: "Live",
              comment: "The screen viewer: the line above the hint after the person took control of a screen they were watching (an info glyph before it). The assistant pauses until the person taps «Done» (ios.live.done): use the same word.")
    }

    static var restartMemory: LocalizedStringResource {
        .init("ios.live.restart.memory", defaultValue: "The screen restarted: a page used too much memory.",
              table: "Live",
              comment: "The screen viewer: the line in the bottom bar above the words card or the watch strip (a circular arrow before it) when the program behind the screen (the assistant's browser) restarted because a web page used too much memory; the screen goes on. Short, one line if possible.")
    }

    static var restartCrash: LocalizedStringResource {
        .init("ios.live.restart.crash", defaultValue: "The screen restarted after a crash.", table: "Live",
              comment: "The screen viewer: the line in the bottom bar above the words card or the watch strip (a circular arrow before it) when the program behind the screen (the assistant's browser) crashed and restarted; the screen goes on. Short, one line if possible.")
    }

    static var darkScreen: LocalizedStringResource {
        .init("ios.live.darkScreen", defaultValue: "Dark screen", table: "Live",
              comment: "The screen viewer: the moon switch in the top bar that shows the web page's picture inverted, so a light page looks dark (for weak eyes). VoiceOver reads it with its on/off state. Short.")
    }

    static var page: LocalizedStringResource {
        .init("ios.live.page", defaultValue: "Page screen", table: "Live",
              comment: "The screen viewer: the accessibility label of the picture of the web page (VoiceOver reads it before the page's title).")
    }
}

// LIVE-SPEC: the address bar, ↻ and the notice lines. «Вставить» and the keyboard's «Перейти» are the system's own.
extension L.Live {
    static var reload: LocalizedStringResource {
        .init("ios.live.reload", defaultValue: "Reload page", table: "Live",
              comment: "The screen viewer: the accessibility label of the circular-arrow button beside the page's address in the top bar, which reloads the web page on the screen. Short.")
    }

    static var address: LocalizedStringResource {
        .init("ios.live.address", defaultValue: "Page address", table: "Live",
              comment: "The screen viewer: the accessibility label of the rounded address pill in the top bar (a lock and the site's domain), and of the text field it turns into when tapped to type another address. Short.")
    }

    static var noticeRefused: LocalizedStringResource {
        .init("ios.live.notice.refused", defaultValue: "This address is closed to the browser", table: "Live",
              comment: "The screen viewer: a short line after the person typed an address the browser module may not open (its rules refuse that site); the page stays where it was. One short sentence, no final period.")
    }

    static var noticeNothingFocused: LocalizedStringResource {
        .init("ios.live.notice.nothingFocused", defaultValue: "No field to paste into — tap a field", table: "Live",
              comment: "The screen viewer: a short line after «Paste» when no text field of the web page has the focus: the person should tap the page's field first, then paste again. One short sentence, no final period.")
    }

    static func noticePastePartial(_ n: Int, of m: Int) -> LocalizedStringResource {
        .init("ios.live.notice.pastePartial", defaultValue: "Pasted \(n) of \(m) characters", table: "Live",
              comment: "The screen viewer: a short line after «Paste» when only part of the copied text went into the web page's field. The first number is how many characters went in, the second how many were copied (always several). Prefer a wording whose noun does not change with the numbers, e.g. «Characters pasted: 150 of 3000».")
    }

    static var noticeNavigateFailed: LocalizedStringResource {
        .init("ios.live.notice.navigateFailed", defaultValue: "The page didn’t open", table: "Live",
              comment: "The screen viewer: a short line after the person typed an address the browser was allowed to open, but the page did not load (no answer, a network error). The old page stays. One short sentence, no final period.")
    }

    static var statusWaiting: LocalizedStringResource {
        .init("ios.live.status.waiting", defaultValue: "Waiting", table: "Live",
              comment: "The screen viewer: the VoiceOver label of the small grey dot in the address pill while the screen waits for the assistant (after «Take control» or «Done», before it answers). One word.")
    }
}
