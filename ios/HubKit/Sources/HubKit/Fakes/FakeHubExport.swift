import Foundation

// FakeHub's export of sealed logins (docs/CONTRACT.md "Tabs", the action kind `export`): the module's saved logins
// ("Save a login", `offerSavedLogins`) through `POST …/tab/export`, as a vault's `exports.login` maps them, with the
// hub's checks of a bundles answer (an item of another form, or sealed to a key none of the person's iPhones holds, is
// dropped and counted). The fake takes any opener of the module (a real module authorizes the action).

extension FakeHub {
    /// The fake module's export (a vault's `exports.login`).
    public static let exportMapping = ExportMapping(forms: [FakeData.deviceForm, FakeData.editLoginForm], url: "site",
                                                    username: "login", password: "password")

    public func tabExportList(moduleID: String, language: String, _ request: TabExportRequest) async throws
        -> TabExportList {
        try await gate()
        let v = try viewer()
        _ = try tabModule(v, moduleID)
        let items = savedLogins(v.id).map { row, saved in
            TabExportListItem(id: row, title: saved.text["alias"] ?? URL(string: saved.site)?.host() ?? saved.site,
                              subtitle: saved.login.isEmpty ? nil : saved.login)
        }
        return TabExportList(export: Self.exportMapping, items: items)
    }

    public func tabExportBundles(moduleID: String, language: String, _ request: TabExportRequest) async throws
        -> TabExportBundles {
        try await gate()
        let v = try viewer()
        _ = try tabModule(v, moduleID)
        guard let ids = request.ids, (1...TabExportRequest.maxIDs).contains(ids.count) else {
            throw fail(400, "invalid", "ids: 1 to \(TabExportRequest.maxIDs)")
        }
        let kids = Set(agreeKIDs(of: v.id))
        var items: [TabExportItem] = []
        var dropped = 0
        for (row, saved) in savedLogins(v.id) where ids.contains(row) {
            guard Self.exportMapping.forms.contains(saved.form), let kid = DeviceBundle.kid(of: saved.bundle),
                  kids.contains(kid)
            else {
                dropped += 1
                continue
            }
            items.append(TabExportItem(id: row, title: saved.text["alias"] ?? URL(string: saved.site)?.host() ?? saved.site,
                                       note: "From the fake vault",
                                       bundle: FormBundle(form: saved.form, value: saved.bundle),
                                       expect: saved.text["site"].map { ["site": $0] } ?? [:]))
        }
        return TabExportBundles(export: Self.exportMapping, items: items, dropped: dropped)
    }

    /// The viewer's saved logins, by row id.
    private func savedLogins(_ person: String) -> [(String, MSavedLogin)] {
        db.push.logins.compactMap { key, saved in
            key.hasPrefix(person + " ") ? (String(key.dropFirst(person.count + 1)), saved) : nil
        }.sorted { $0.0 < $1.0 }
    }
}
