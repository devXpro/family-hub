// Generated from the tunnel card's string spec; the words live in Resources/Tunnel.xcstrings.
import Foundation

// The words of the tunnel card (mockups FORKS.md, Part T): the family's «Интернет семьи» and the superadmin's
// «Туннель хаба», in their own table `Tunnel.xcstrings`.

extension L {
    /// The tunnel card's words.
    enum Tunnel {}
}

extension L.Tunnel {
    static var familyTitle: LocalizedStringResource {
        .init("tunnel.family.title", defaultValue: "Family internet", table: "Tunnel",
              comment: "The row on the Family tab and the page's large title: the family's own internet tunnel through its home router. Short.")
    }

    static var hubTitle: LocalizedStringResource {
        .init("tunnel.hub.title", defaultValue: "Hub tunnel", table: "Tunnel",
              comment: "The row in Admin → System and the page's large title: the hub's own tunnel that modules may use. Short.")
    }

    static var familyIntro: LocalizedStringResource {
        .init("tunnel.family.intro", defaultValue: "Ticked services go online through your home router: sites see your home's address, not the server's.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the explanation under the large title.")
    }

    static var hubIntro: LocalizedStringResource {
        .init("tunnel.hub.intro", defaultValue: "Ticked modules go online through this tunnel, e.g. from a Polish address when a site blocks the server. A family with its own tunnel sends its services through that one instead.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the explanation under the hub tunnel's large title.")
    }

    static var emptyTitle: LocalizedStringResource {
        .init("tunnel.empty.title", defaultValue: "No tunnel yet", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the title of the card when no profile is uploaded yet.")
    }

    static var emptyText: LocalizedStringResource {
        .init("tunnel.empty.text", defaultValue: "On your router, add a WireGuard client that routes all traffic, and upload its .conf file.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the text under «No tunnel yet». WireGuard is a product name; .conf is a file extension.")
    }

    static var upload: LocalizedStringResource {
        .init("tunnel.upload", defaultValue: "Upload profile", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the button that uploads the router's WireGuard profile; it opens a menu (a file or a QR code).")
    }

    static var uploadFile: LocalizedStringResource {
        .init("tunnel.upload.file", defaultValue: "Choose a file", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the upload menu's item that picks a .conf file; also a button in the scanner. Short.")
    }

    static var uploadScan: LocalizedStringResource {
        .init("tunnel.upload.scan", defaultValue: "Scan code", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the upload menu's item that opens the camera to scan the profile's QR code; also the scanner's title. Short.")
    }

    static var emptyFootnote: LocalizedStringResource {
        .init("tunnel.empty.footnote", defaultValue: "The profile's secret key is stored encrypted and never shown again.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the footnote under the upload card.")
    }

    static var problemsTitle: LocalizedStringResource {
        .init("tunnel.problems.title", defaultValue: "This profile doesn't fit", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the title of the red box that lists why an uploaded profile was refused.")
    }

    static func problemLine(_ line: Int, _ text: String) -> LocalizedStringResource {
        .init("tunnel.problems.line", defaultValue: "Line \(line): \(text)", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): one refusal in the red box. The number is the line of the file; the text is the reason (starts lowercase).")
    }

    static var uploadAnother: LocalizedStringResource {
        .init("tunnel.upload.another", defaultValue: "Upload another profile", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the button under a refused profile's problems; it opens the same menu (a file or a QR code).")
    }

    static var scanHint: LocalizedStringResource {
        .init("tunnel.scan.hint", defaultValue: "The WireGuard client's QR code, in its app or on the router's page.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «Point the camera at the QR code» in the scanner: what code to scan.")
    }

    static var fileUnreadable: LocalizedStringResource {
        .init("tunnel.file.unreadable", defaultValue: "This file can't be read as a profile.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): an error when the chosen file is not text (not a .conf profile).")
    }

    static var code_conf_parse: LocalizedStringResource {
        .init("tunnel.code.conf_parse", defaultValue: "it can't be read as a WireGuard profile", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_unknown_key: LocalizedStringResource {
        .init("tunnel.code.conf_unknown_key", defaultValue: "this setting isn't supported (e.g. PostUp): remove the line", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_duplicate_key: LocalizedStringResource {
        .init("tunnel.code.conf_duplicate_key", defaultValue: "the setting is repeated", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_missing_section: LocalizedStringResource {
        .init("tunnel.code.conf_missing_section", defaultValue: "there's no [Interface] or [Peer] section", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_missing_key: LocalizedStringResource {
        .init("tunnel.code.conf_missing_key", defaultValue: "a required setting is missing", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_multiple_interfaces: LocalizedStringResource {
        .init("tunnel.code.conf_multiple_interfaces", defaultValue: "more than one [Interface] section", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_multiple_peers: LocalizedStringResource {
        .init("tunnel.code.conf_multiple_peers", defaultValue: "more than one [Peer] section", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_not_full_tunnel: LocalizedStringResource {
        .init("tunnel.code.conf_not_full_tunnel", defaultValue: "AllowedIPs must route all traffic: 0.0.0.0/0", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_bad_endpoint: LocalizedStringResource {
        .init("tunnel.code.conf_bad_endpoint", defaultValue: "the router's address (Endpoint) is wrong", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_bad_address: LocalizedStringResource {
        .init("tunnel.code.conf_bad_address", defaultValue: "the tunnel address must be private: 10.x, 172.16–31.x, 192.168.x or 100.64–127.x", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_address_taken: LocalizedStringResource {
        .init("tunnel.code.conf_address_taken", defaultValue: "another tunnel on the server has this address: give the client another one", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_bad_key: LocalizedStringResource {
        .init("tunnel.code.conf_bad_key", defaultValue: "the key is wrong", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var code_conf_bad_value: LocalizedStringResource {
        .init("tunnel.code.conf_bad_value", defaultValue: "the value is wrong", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused, after «Line N:». Starts lowercase. Keep setting names ([Interface], AllowedIPs…) as they are.")
    }

    static var codeOther: LocalizedStringResource {
        .init("tunnel.code.other", defaultValue: "the profile breaks a rule of the hub", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a reason a profile is refused that the app doesn't know. Starts lowercase.")
    }

    static var warn_conf_ipv6_dropped: LocalizedStringResource {
        .init("tunnel.warn.conf_ipv6_dropped", defaultValue: "The IPv6 address is left out: services go through the tunnel over IPv4 only.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a note about the uploaded profile, in the profile sheet's «Notes».")
    }

    static var warn_conf_dns_ignored: LocalizedStringResource {
        .init("tunnel.warn.conf_dns_ignored", defaultValue: "The profile's DNS isn't used: the server looks up the sites' addresses.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a note about the uploaded profile, in the profile sheet's «Notes».")
    }

    static var warn_conf_listen_port_ignored: LocalizedStringResource {
        .init("tunnel.warn.conf_listen_port_ignored", defaultValue: "ListenPort isn't needed and isn't used.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a note about the uploaded profile, in the profile sheet's «Notes».")
    }

    static var connecting: LocalizedStringResource {
        .init("tunnel.connecting", defaultValue: "Connecting…", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the status title while the server sets the tunnel up; also the Family row's value.")
    }

    static var connectingText: LocalizedStringResource {
        .init("tunnel.connecting.text", defaultValue: "The server is setting up the tunnel", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «Connecting…».")
    }

    static var up: LocalizedStringResource {
        .init("tunnel.up", defaultValue: "Working", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the status title when the tunnel works; also the Family row's value.")
    }

    static var exitPoland: LocalizedStringResource {
        .init("tunnel.exit.pl", defaultValue: "Exit via Poland", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «Working»: the exit check found a Polish address. Followed by the IP address.")
    }

    static func exitCountry(_ country: String) -> LocalizedStringResource {
        .init("tunnel.exit.country", defaultValue: "Exit: \(country)", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «Working»: the country of the exit address (a country name). Followed by the IP address.")
    }

    static var upBeforeCheck: LocalizedStringResource {
        .init("tunnel.up.unchecked", defaultValue: "The router answers", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «Working» before any exit check.")
    }

    static func answered(_ ago: String) -> LocalizedStringResource {
        .init("tunnel.answered", defaultValue: "Router answered \(ago)", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): footnote part: when the router last answered. The placeholder is a relative time like «20 s ago».")
    }

    static func checkedAt(_ time: String) -> LocalizedStringResource {
        .init("tunnel.checked.at", defaultValue: "checked at \(time)", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): footnote part: the clock time of the last exit check, e.g. 12:15.")
    }

    static var check: LocalizedStringResource {
        .init("tunnel.check", defaultValue: "Check", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the button that checks the tunnel's exit address. Short.")
    }

    static var checkFailed: LocalizedStringResource {
        .init("tunnel.check.failed", defaultValue: "The check failed: the check site didn't answer through the tunnel.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the footnote when the last exit check failed.")
    }

    static var checkTooOften: LocalizedStringResource {
        .init("tunnel.check.too_often", defaultValue: "Too often, try again in a minute.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a short message after too many checks.")
    }

    static var down: LocalizedStringResource {
        .init("tunnel.down", defaultValue: "The tunnel is down", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the status title when the tunnel is down (it recovers by itself).")
    }

    static func downSince(_ time: String) -> LocalizedStringResource {
        .init("tunnel.down.since", defaultValue: "Router not answering since \(time)", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «The tunnel is down»: since when, a clock time like 12:12.")
    }

    static var downNoTime: LocalizedStringResource {
        .init("tunnel.down.notime", defaultValue: "Router not answering", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «The tunnel is down» when the time is unknown.")
    }

    static var downWait: LocalizedStringResource {
        .init("tunnel.down.wait", defaultValue: "services wait", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): after «Router not answering since 12:12 ·»: the services are held back.")
    }

    static var downDirect: LocalizedStringResource {
        .init("tunnel.down.direct", defaultValue: "services go direct", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): after «Router not answering since 12:12 ·»: the services go past the tunnel.")
    }

    static func hubDownWait(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.hub.down.wait", defaultValue: "\(n) modules wait", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): after «Router not answering since 12:12 ·»: how many modules wait.")
    }

    static func hubDownDirectAfter(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.hub.down.direct_after", defaultValue: "\(n) go direct", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): after «2 modules wait,»: how many go direct (the word «modules» is not repeated).")
    }

    static func hubDownDirect(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.hub.down.direct", defaultValue: "\(n) modules go direct", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): after «Router not answering since 12:12 ·»: how many modules go direct.")
    }

    static var downFootnote: LocalizedStringResource {
        .init("tunnel.down.footnote", defaultValue: "Check that the router is on and the home has internet. The tunnel comes back by itself.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the footnote while the family's tunnel is down.")
    }

    static var downFootnoteHub: LocalizedStringResource {
        .init("tunnel.hub.down.footnote", defaultValue: "Check that the router is on and online. The tunnel comes back by itself.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): the footnote while the hub's tunnel is down.")
    }

    static func hubNotConnected(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.hub.warn.modules", defaultValue: "\(n) modules not connected", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): a warning line: modules whose route failed.")
    }

    static func hubBrokenFamilies(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.hub.warn.families", defaultValue: "\(n) family tunnels with errors", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): a warning line: families whose own tunnel has an error.")
    }

    static var errorTitle: LocalizedStringResource {
        .init("tunnel.error.title", defaultValue: "The server couldn't set up the tunnel", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the status title when the server couldn't set the tunnel up (needs action).")
    }

    static func errorAddress(_ address: String) -> LocalizedStringResource {
        .init("tunnel.error.address_refused", defaultValue: "The address \(address) is taken on the server. Give the client on the router another private address and upload the profile again.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): why the tunnel failed. The placeholder is an IP address like 10.66.0.2.")
    }

    static var errorEndpointRefused: LocalizedStringResource {
        .init("tunnel.error.endpoint_refused", defaultValue: "The router's address isn't public. The profile needs the router's public address or its name.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): why the tunnel failed.")
    }

    static func errorEndpointUnresolved(_ host: String) -> LocalizedStringResource {
        .init("tunnel.error.endpoint_unresolved", defaultValue: "The name \(host) can't be found. Check the router's name (DDNS) in the profile.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): why the tunnel failed. The placeholder is a host name like vpn.example.net. DDNS stays as is.")
    }

    static var errorTunnel: LocalizedStringResource {
        .init("tunnel.error.tunnel_error", defaultValue: "Upload the profile again. If that doesn't help, write to the hub's administrator.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): why the tunnel failed, when the reason is unknown.")
    }

    static var replace: LocalizedStringResource {
        .init("tunnel.replace", defaultValue: "Replace profile", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the accent row that uploads a new profile in place of the current one.")
    }

    static var profileUnreadable: LocalizedStringResource {
        .init("tunnel.profile_error.unreadable", defaultValue: "The hub can't open the saved profile", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the status title when the hub can't open the stored profile.")
    }

    static var profileInvalid: LocalizedStringResource {
        .init("tunnel.profile_error.invalid", defaultValue: "The saved profile no longer fits", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the status title when the stored profile breaks a rule now.")
    }

    static var profileRefused: LocalizedStringResource {
        .init("tunnel.profile_error.refused", defaultValue: "The server refused the profile. It tries again in 30 minutes.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the status title when the server refused the profile.")
    }

    static var profileTooMany: LocalizedStringResource {
        .init("tunnel.profile_error.too_many", defaultValue: "The server has no room for another tunnel", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the status title when the server has no room for another tunnel.")
    }

    static var profileErrorText: LocalizedStringResource {
        .init("tunnel.profile_error.text", defaultValue: "Upload the profile again or remove the tunnel.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under a stored profile's problem.")
    }

    static var unavailableTitle: LocalizedStringResource {
        .init("tunnel.unavailable.title", defaultValue: "Tunnels aren't available", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the only card when the server runs no tunnels.")
    }

    static var unavailableText: LocalizedStringResource {
        .init("tunnel.unavailable.text", defaultValue: "They aren't enabled on this server. Ask the hub's administrator.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «Tunnels aren't available».")
    }

    static var profileRow: LocalizedStringResource {
        .init("tunnel.profile.row", defaultValue: "Profile", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the row that opens the profile's facts. One word.")
    }

    static var profileSheetTitle: LocalizedStringResource {
        .init("tunnel.profile.title", defaultValue: "Tunnel profile", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the title of the sheet with the profile's facts.")
    }

    static var factRouter: LocalizedStringResource {
        .init("tunnel.fact.router", defaultValue: "Router", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a fact label: the router's address and port.")
    }

    static var factAddress: LocalizedStringResource {
        .init("tunnel.fact.address", defaultValue: "Tunnel address", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a fact label: the client's address inside the tunnel.")
    }

    static var factKey: LocalizedStringResource {
        .init("tunnel.fact.key", defaultValue: "Router public key", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a fact label: the router's public key (shortened).")
    }

    static var factPSK: LocalizedStringResource {
        .init("tunnel.fact.psk", defaultValue: "Pre-shared key", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a fact label: whether the profile has a WireGuard pre-shared key. The value is «yes» or «no».")
    }

    static var yes: LocalizedStringResource {
        .init("tunnel.fact.yes", defaultValue: "yes", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the value of «Pre-shared key» when there is one. Lowercase.")
    }

    static var no: LocalizedStringResource {
        .init("tunnel.fact.no", defaultValue: "no", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the value of «Pre-shared key» when there is none. Lowercase.")
    }

    static var factUploaded: LocalizedStringResource {
        .init("tunnel.fact.uploaded", defaultValue: "Uploaded", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a fact label: when the profile was uploaded.")
    }

    static var warningsHeader: LocalizedStringResource {
        .init("tunnel.profile.notes", defaultValue: "Notes", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the header of the profile's notes (warnings).")
    }

    static var replaceFootnote: LocalizedStringResource {
        .init("tunnel.replace.footnote", defaultValue: "Sessions going through the tunnel end.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under «Replace profile».")
    }

    static var remove: LocalizedStringResource {
        .init("tunnel.remove", defaultValue: "Remove tunnel", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the red row that removes the tunnel.")
    }

    static var removeTitle: LocalizedStringResource {
        .init("tunnel.remove.title", defaultValue: "Remove the tunnel?", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the question before removing the tunnel.")
    }

    static var removeText: LocalizedStringResource {
        .init("tunnel.remove.text", defaultValue: "Services go direct from the server again.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the text of the question before removing the tunnel.")
    }

    static func removeSessions(_ n: Int, _ names: String) -> LocalizedStringResource {
        .init("tunnel.remove.sessions", defaultValue: "\(n) sessions end: \(names).", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): appended to the removal question: the sessions that end, then the people's names («Alice and Bob»).")
    }

    static var removeButton: LocalizedStringResource {
        .init("tunnel.remove.button", defaultValue: "Remove", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the red button of the removal question. Short.")
    }

    static var modulesHeader: LocalizedStringResource {
        .init("tunnel.modules.header", defaultValue: "Through the tunnel", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the header of the list of services or modules that go through the tunnel.")
    }

    static var modulesFooterFamily: LocalizedStringResource {
        .init("tunnel.modules.footer.family", defaultValue: "You can tick services that visit sites on your behalf. The others always work straight from the server.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under the family's list of services.")
    }

    static var modulesFooterHub: LocalizedStringResource {
        .init("tunnel.modules.footer.hub", defaultValue: "Unticked modules go direct from the server.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): under the list of modules.")
    }

    static var summaryBlock: LocalizedStringResource {
        .init("tunnel.summary.block", defaultValue: "Block if it drops", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a service's setting: when the tunnel drops, it waits. Short.")
    }

    static var summaryDirect: LocalizedStringResource {
        .init("tunnel.summary.direct", defaultValue: "Direct if it drops", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a service's setting: when the tunnel drops, it goes past it. Short.")
    }

    static var summaryByModule: LocalizedStringResource {
        .init("tunnel.summary.module", defaultValue: "as the module asks", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): after the setting: it is the module's own default. Lowercase, short.")
    }

    static var summaryLAN: LocalizedStringResource {
        .init("tunnel.summary.lan", defaultValue: "home network", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): after the setting: the service may reach the home network. Lowercase, short.")
    }

    static var ownBadge: LocalizedStringResource {
        .init("tunnel.badge.own", defaultValue: "own settings", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a small badge: the service has its own settings here. Lowercase, 1–2 words.")
    }

    static func routeTunnel(_ time: String) -> LocalizedStringResource {
        .init("tunnel.route.tunnel", defaultValue: "through the tunnel since \(time)", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a green badge: the route goes through the tunnel since a clock time like 12:10. Lowercase.")
    }

    static var routePending: LocalizedStringResource {
        .init("tunnel.route.pending", defaultValue: "waiting for the tunnel", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a grey badge: the route waits for the tunnel. Lowercase.")
    }

    static var routeDirect: LocalizedStringResource {
        .init("tunnel.route.direct", defaultValue: "goes direct", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): an orange badge: the route goes past the tunnel. Lowercase.")
    }

    static var routeError: LocalizedStringResource {
        .init("tunnel.route.error", defaultValue: "route error", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a red badge: the route failed. Lowercase.")
    }

    static var tooManyRoutes: LocalizedStringResource {
        .init("tunnel.too_many_routes", defaultValue: "The server already routes as much as it can.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): an error when ticking one more module.")
    }

    static func moreLabel(_ module: String) -> LocalizedStringResource {
        .init("tunnel.more.label", defaultValue: "\(module) settings", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): VoiceOver label of the «•••» button of a service's row; the placeholder is its name.")
    }

    static var generalHeader: LocalizedStringResource {
        .init("tunnel.general.header.family", defaultValue: "For all services", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the header of the settings that apply to all services.")
    }

    static var generalHeaderHub: LocalizedStringResource {
        .init("tunnel.general.header.hub", defaultValue: "For all modules", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): the header of the settings that apply to all modules.")
    }

    static var killSwitch: LocalizedStringResource {
        .init("tunnel.kill_switch", defaultValue: "Block if it drops", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the switch: hold traffic back while the tunnel is down.")
    }

    static var killSwitchText: LocalizedStringResource {
        .init("tunnel.kill_switch.text.family", defaultValue: "Services wait for the tunnel to come back. Off: after 3 minutes they go direct from the server.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under the switch «Block if it drops».")
    }

    static var killSwitchTextHub: LocalizedStringResource {
        .init("tunnel.kill_switch.text.hub", defaultValue: "Modules wait for the tunnel to come back. Off: after 3 minutes they go direct from the server.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): under the switch «Block if it drops».")
    }

    static func overrideTitle(_ module: String) -> LocalizedStringResource {
        .init("tunnel.override.title", defaultValue: "\(module) in the tunnel", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the title of a service's own settings sheet; the placeholder is its name.")
    }

    static var overrideDrops: LocalizedStringResource {
        .init("tunnel.override.drops", defaultValue: "If the tunnel drops", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the header of the choice what a service does when the tunnel drops.")
    }

    static var defaultBlock: LocalizedStringResource {
        .init("tunnel.override.default.block", defaultValue: "Default: block", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the first choice: the default, which is to block.")
    }

    static var defaultDirect: LocalizedStringResource {
        .init("tunnel.override.default.direct", defaultValue: "Default: direct", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the first choice: the default, which is to go direct.")
    }

    static var sourceModule: LocalizedStringResource {
        .init("tunnel.override.source.module", defaultValue: "As the module asks", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under the default choice: the module chose it.")
    }

    static var sourceTunnel: LocalizedStringResource {
        .init("tunnel.override.source.tunnel", defaultValue: "As set for all", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under the default choice: it follows «For all services».")
    }

    static var optBlock: LocalizedStringResource {
        .init("tunnel.override.block", defaultValue: "Block", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a choice: block. Short.")
    }

    static var optBlockText: LocalizedStringResource {
        .init("tunnel.override.block.text", defaultValue: "Services wait for the tunnel to come back", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under the choice «Block».")
    }

    static var optDirect: LocalizedStringResource {
        .init("tunnel.override.direct", defaultValue: "Direct", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a choice: go direct. Short.")
    }

    static var optDirectText: LocalizedStringResource {
        .init("tunnel.override.direct.text", defaultValue: "After 3 minutes, direct from the server", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under the choice «Direct».")
    }

    static var overrideFooter: LocalizedStringResource {
        .init("tunnel.override.footer", defaultValue: "Sessions open now will end, or sites would notice the new address.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under the choice what a service does when the tunnel drops.")
    }

    static var lanTitle: LocalizedStringResource {
        .init("tunnel.lan", defaultValue: "Home network", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a service's switch: it may reach addresses on the home network.")
    }

    static func lanText(_ module: String) -> LocalizedStringResource {
        .init("tunnel.lan.text", defaultValue: "\(module) will be able to reach addresses on your home network. To turn it on, confirm it's you.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): under the switch «Home network»; the placeholder is the service's name.")
    }

    static func confirmEndTitle(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.confirm.end.title", defaultValue: "End \(n) sessions?", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the question before a change that ends running sessions.")
    }

    static func confirmEndOne(_ names: String) -> LocalizedStringResource {
        .init("tunnel.confirm.end.one", defaultValue: "\(names) starts again with the new address.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the question's text when one person's session ends; the placeholder is the name.")
    }

    static func confirmEndMany(_ names: String) -> LocalizedStringResource {
        .init("tunnel.confirm.end.many", defaultValue: "\(names) start again with the new address.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the question's text when several people's sessions end; the placeholder is the names («Alice and Bob»).")
    }

    static var confirmEndButton: LocalizedStringResource {
        .init("tunnel.confirm.end.button", defaultValue: "End", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the button of the question that ends the sessions. Short.")
    }

    static var eventsHeader: LocalizedStringResource {
        .init("tunnel.events.header", defaultValue: "Events", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the header of the tunnel's events.")
    }

    static var eventsSheetTitle: LocalizedStringResource {
        .init("tunnel.events.title", defaultValue: "Tunnel events", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the title of the sheet with all the tunnel's events.")
    }

    static var eventProfile: LocalizedStringResource {
        .init("tunnel.event.profile", defaultValue: "Profile uploaded", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): an event: a profile was uploaded.")
    }

    static var eventDownBlocked: LocalizedStringResource {
        .init("tunnel.event.down_blocked", defaultValue: "The tunnel stopped, services waited", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): an event: the tunnel stopped and services waited.")
    }

    static var eventDownDirect: LocalizedStringResource {
        .init("tunnel.event.down_direct", defaultValue: "The tunnel stopped, services went direct", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): an event: the tunnel stopped and services went direct.")
    }

    static var eventRestored: LocalizedStringResource {
        .init("tunnel.event.restored", defaultValue: "The tunnel works again", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): an event: the tunnel works again.")
    }

    static func allEvents(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.events.all", defaultValue: "All events (\(n))", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): the row that opens every event, with their number.")
    }

    static func today(_ time: String) -> LocalizedStringResource {
        .init("tunnel.time.today", defaultValue: "today, \(time)", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): an event's time today; the placeholder is a clock time like 09:41. Lowercase.")
    }

    static func yesterday(_ time: String) -> LocalizedStringResource {
        .init("tunnel.time.yesterday", defaultValue: "yesterday, \(time)", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): an event's time yesterday; the placeholder is a clock time like 21:00. Lowercase.")
    }

    static func agoSeconds(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.ago.seconds", defaultValue: "\(n) s ago", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a relative time in seconds, abbreviated without a dot.")
    }

    static func agoMinutes(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.ago.minutes", defaultValue: "\(n) min ago", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a relative time in minutes, abbreviated without a dot.")
    }

    static func agoHours(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.ago.hours", defaultValue: "\(n) h ago", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a relative time in hours, abbreviated without a dot.")
    }

    static func agoDays(_ n: Int) -> LocalizedStringResource {
        .init("tunnel.ago.days", defaultValue: "\(n) days ago", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page): a relative time in days, in full words.")
    }

    static var brokenHeader: LocalizedStringResource {
        .init("tunnel.broken.header", defaultValue: "Family tunnels with errors", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): the header of families' tunnels that have an error.")
    }

    static var brokenFooter: LocalizedStringResource {
        .init("tunnel.broken.footer", defaultValue: "Only the family's code and the error are shown. Removing doesn't read the profile; the family's log gets an entry.", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): under families' broken tunnels.")
    }

    static var brokenUnreadable: LocalizedStringResource {
        .init("tunnel.broken.unreadable", defaultValue: "can't be read", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): a family tunnel's error. Lowercase, short.")
    }

    static var brokenInvalid: LocalizedStringResource {
        .init("tunnel.broken.invalid", defaultValue: "doesn't fit", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): a family tunnel's error. Lowercase, short.")
    }

    static var brokenRefused: LocalizedStringResource {
        .init("tunnel.broken.refused", defaultValue: "the server refused it", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): a family tunnel's error. Lowercase, short.")
    }

    static var brokenTooMany: LocalizedStringResource {
        .init("tunnel.broken.too_many", defaultValue: "no room", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): a family tunnel's error. Lowercase, short.")
    }

    static var brokenRemove: LocalizedStringResource {
        .init("tunnel.broken.remove", defaultValue: "Remove", table: "Tunnel",
              comment: "Tunnel card (the family's «Family internet» page or the superadmin's «Hub tunnel» page) (hub): the button that removes a family's broken tunnel. Short.")
    }

    static var stepUpUpload: LocalizedStringResource {
        .init("tunnel.stepup.upload", defaultValue: "upload the tunnel profile", table: "Tunnel",
              comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
    }

    static var stepUpRemove: LocalizedStringResource {
        .init("tunnel.stepup.remove", defaultValue: "remove the tunnel", table: "Tunnel",
              comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
    }

    static func stepUpLAN(_ module: String) -> LocalizedStringResource {
        .init("tunnel.stepup.lan.family", defaultValue: "open your home network to the service “\(module)”", table: "Tunnel",
              comment: "Words after \"To\" in the Face ID prompt. The placeholder is a service's name. Lowercase.")
    }

    static func stepUpLANHub(_ module: String) -> LocalizedStringResource {
        .init("tunnel.stepup.lan.hub", defaultValue: "open the home network to the module “\(module)”", table: "Tunnel",
              comment: "Words after \"To\" in the Face ID prompt. The placeholder is a module's name. Lowercase.")
    }

    static var stepUpBroken: LocalizedStringResource {
        .init("tunnel.stepup.broken", defaultValue: "remove a family's broken tunnel", table: "Tunnel",
              comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
    }

    static var entryUp: LocalizedStringResource {
        .init("tunnel.entry.up", defaultValue: "Working", table: "Tunnel",
              comment: "The value at the end of the «Family internet» row: the tunnel works. One word.")
    }

    static var entryNone: LocalizedStringResource {
        .init("tunnel.entry.none", defaultValue: "Not set up", table: "Tunnel",
              comment: "The value at the end of the «Family internet» row: no tunnel set up. Short.")
    }

    static var entryDown: LocalizedStringResource {
        .init("tunnel.entry.down", defaultValue: "Down", table: "Tunnel",
              comment: "The value at the end of the «Family internet» row: the tunnel is down. Short.")
    }

    static var entryError: LocalizedStringResource {
        .init("tunnel.entry.error", defaultValue: "Error", table: "Tunnel",
              comment: "The value at the end of the «Family internet» row: the tunnel has an error. One word.")
    }

    static var entryUnavailable: LocalizedStringResource {
        .init("tunnel.entry.unavailable", defaultValue: "Unavailable", table: "Tunnel",
              comment: "The value at the end of the «Family internet» row: tunnels aren't available on this server. One word.")
    }
}
