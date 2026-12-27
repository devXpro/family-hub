import Foundation

// A sample of the generic tab elements of the UI-0 interface (the attention card, section search, file-type leads,
// badges, the `copy`, `url` and `live` actions, the `qr` and `steps` blocks, facts in mono, phone variants), drawn on
// the school module's tab so that tests and screenshots see every element from contract fields. All data is invented:
// example.net, made-up people and codes.

extension FakeHub {
    /// What the elements sample shows.
    public enum ElementsSample: String, Sendable, CaseIterable {
        /// A session runs and the module waits for the person: the attention card on top.
        case handoff
        /// A session runs; nothing waits.
        case running
        /// Nothing yet: no session, no files, no sites, the vault not connected.
        case empty
    }

    /// The school module's tab becomes the elements sample (its label and icon too), in Russian, as a module writes it
    /// for `Accept-Language: ru`.
    public func offerTabElements(_ sample: ElementsSample) {
        db.push.elements = sample
    }

    /// The module whose tab the sample takes.
    static let elementsModule = "school"

    /// The sample's live session id.
    public static let elementsLive = "l-0123456789abcdef"

    /// The sample's public file link: the module's public sub-path on this hub.
    func elementsFileURL(_ name: String) -> String {
        "\(origin.string)/api/\(Self.elementsModule)/public/f/T0k3n/\(name)"
    }

    /// The sample's tab in the account: «Браузер» with the globe.
    func elementsTab(_ module: String) -> ModuleTab? {
        guard db.push.elements != nil, module == Self.elementsModule else { return nil }
        return ModuleTab(title: ["en": "Browser", "ru": "Браузер"], icon: "globe")
    }

    func elementsDocument(_ module: String) -> TabDocument? {
        guard let sample = db.push.elements, module == Self.elementsModule else { return nil }
        let screen = TabAction(id: "screen", title: "Открыть экран браузера", icon: "screen", live: Self.elementsLive)
        let end = TabAction(id: "end", title: "Завершить", style: .destructive,
                            confirm: "Завершить сессию? Профиль сохранится.", icon: "power")
        var sections: [TabSection] = []
        switch sample {
        case .handoff, .running:
            sections.append(TabSection(id: "session", title: "Сессия", rows: [
                TabRow(id: "run", title: "Работает · shop.example.net", subtitle: "с 12:10 · не закроется до 13:00",
                       actions: [screen, end], lead: .symbol("play", tone: .success)),
            ]))
            sections.append(TabSection(id: "files", title: "Файлы",
                                       footer: "7 файлов · 5,0 МБ из 1 ГБ. Файлы без ссылки удаляются через 30 дней после загрузки.",
                                       rows: elementsFiles(), preview: 5, search: .placeholder("Поиск по файлам")))
            sections.append(TabSection(id: "profile", title: "Профиль",
                                       footer: "Последнее сохранение пропустило ads.example.net, cdn.example.net: слишком много данных.",
                                       rows: [TabRow(id: "partial", title: "Часть данных не сохранилась",
                                                     lead: .symbol("attention", tone: .warning))]))
            sections.append(TabSection(id: "sites", title: "Сайты", rows: elementsSites(), preview: 3))
        case .empty:
            sections.append(TabSection(id: "session", title: "Сессия",
                                       footer: "Ассистент запустит его, когда понадобится браузер.",
                                       rows: [TabRow(id: "idle", title: "Не запущен", lead: .symbol("moon"))]))
            sections.append(TabSection(id: "files", title: "Файлы",
                                       footer: "Файлы, которые скачает браузер, видите только вы. Они хранятся 30 дней, если ими не поделиться.",
                                       rows: [TabRow(id: "none", title: "Загрузок пока нет", lead: .symbol("download"))]))
            sections.append(TabSection(id: "sites", title: "Сайты",
                                       footer: "Сайты появятся, когда браузер впервые остановится.",
                                       rows: [TabRow(id: "none", title: "Пока ничего не сохранено", lead: .symbol("globe"))]))
        }
        // A fresh profile has nothing to reset (B10).
        if sample != .empty {
            sections.append(TabSection(id: "reset", footer: "Удалит все cookies, входы и данные сайтов браузера.", rows: [
                TabRow(id: "reset", title: "Сбросить профиль",
                       actions: [TabAction(id: "reset", title: "Сбросить", style: .destructive,
                                           confirm: "Сбросить весь профиль браузера? Вы выйдете со всех сайтов.")],
                       lead: .symbol("reset", tone: .danger), tap: "reset"),
            ]))
        }
        switch sample {
        case .empty:
            // Not connected: the accent call to action; its pairing page (`vault`/`pair`) holds the QR element.
            sections.append(TabSection(id: "vault", title: "Сейф",
                                       footer: "Ассистенты смогут входить на сайты с вашими логинами из Сейфа, не видя паролей.",
                                       rows: [TabRow(id: "connect", title: "Подключить к Сейфу",
                                                     actions: [TabAction(id: "pair", title: "Подключить к Сейфу")],
                                                     lead: .symbol("link", tone: .accent), tap: "pair")]))
        default:
            sections.append(TabSection(id: "vault", title: "Сейф", rows: [
                TabRow(id: "connected", title: "Подключён к Сейфу", subtitle: "Проверено 2 мин назад",
                       badge: TabBadge(text: "на связи", tone: .success), page: true,
                       lead: .symbol("done", tone: .success)),
            ]))
        }
        let attention = sample == .handoff
            ? TabAttention(title: "Решите капчу на shop.example.net и нажмите „Готово“",
                           subtitle: "Просьба ассистента · с 12:18", tone: .warning, action: screen)
            : nil
        return TabDocument(title: nil, sections: sections, refreshAfter: 15, attention: attention)
    }

    private func elementsFiles() -> [TabRow] {
        func file(_ id: String, _ name: String, _ meta: String, _ lead: String, badge: TabBadge? = nil,
                  shared: Bool = false) -> TabRow {
            var actions = [TabAction(id: "download", title: "Скачать", icon: "download", url: elementsFileURL(name))]
            if shared {
                actions.append(TabAction(id: "copy-link", title: "Скопировать ссылку", icon: "copy",
                                         copy: elementsFileURL(name)))
                actions.append(TabAction(id: "unshare", title: "Закрыть доступ", icon: "disconnect"))
            } else {
                actions.append(TabAction(id: "share", title: "Поделиться на 24 ч", icon: "share"))
            }
            actions.append(TabAction(id: "delete", title: "Удалить", style: .destructive,
                                     confirm: "Удалить файл? Ссылка на него тоже перестанет работать.", icon: "trash"))
            return TabRow(id: id, title: name, subtitle: meta, badge: badge, actions: actions,
                          lead: .symbol(lead))
        }
        return [
            file("f1", "Билеты Wrocław–Kraków.pdf", "248 КБ · 2 ч назад", "file-pdf",
                 badge: TabBadge(text: "по ссылке", tone: .accent), shared: true),
            file("f2", "Счёт 12-2026.pdf", "96 КБ · вчера", "file-pdf"),
            file("f3", "Витрина.png", "1,4 МБ · вчера", "file-image"),
            file("f4", "Выписка-ноябрь.csv", "18 КБ · 3 дня назад", "file-sheet"),
            file("f5", "Заказы-2026.zip", "3,2 МБ · 27 дней назад", "file-archive",
                 badge: TabBadge(text: "ещё 3 дня", tone: .warning)),
            file("f6", "Договор аренды.docx", "41 КБ · 5 дней назад", "file-doc"),
            file("f7", "Чек.txt", "2 КБ · 6 дней назад", "file-text"),
        ]
    }

    private func elementsSites() -> [TabRow] {
        ["shop", "mail", "tickets", "bank", "maps", "news", "forum", "video", "cloud", "travel"].map { name in
            let host = "\(name).example.net"
            return TabRow(id: name, title: host,
                          actions: [TabAction(id: "clear", title: "Очистить данные", style: .destructive,
                                              confirm: "Удалить cookies и данные этого сайта? Вы выйдете из аккаунта на нём.")],
                          lead: .monogram(String(name.prefix(2)).uppercased(), key: host))
        }
    }

    /// A page of the sample: the vault's pairing (the QR element and the steps) or its connection (facts in mono).
    func elementsPage(_ module: String, section: String, row: String) -> TabPage? {
        guard db.push.elements != nil, module == Self.elementsModule, section == "vault" else { return nil }
        switch row {
        case "pair":
            return TabPage(title: "Подключение к Сейфу", subtitle: "Код действует ещё 9 мин", blocks: [
                TabBlock(type: "qr", title: "Введите или отсканируйте в Сейфе", text: "K7QXM2PAR9TDW4HE",
                         caption: "K7QX M2PA R9TD W4HE"),
                TabBlock(type: "steps", title: "Как подключить", steps: [
                    "На iPhone откройте Сейф в приложении Family Hub.",
                    "Нажмите «Новое\u{00A0}подключение» и отсканируйте код или введите его.",
                    "Подтвердите через Face\u{00A0}ID: браузер подключится сам.",
                ], phone: TabBlockPhone(steps: [
                    "Скопируйте код.",
                    "Откройте Сейф и нажмите «Новое\u{00A0}подключение».",
                    "Вставьте код и подтвердите через Face\u{00A0}ID: браузер подключится сам.",
                ])),
            ], actions: [TabAction(id: "cancel", title: "Отменить", style: .destructive)],
                           lead: .symbol("qrcode", tone: .accent))
        case "connected":
            return TabPage(title: "Подключён к Сейфу", blocks: [
                TabBlock(type: "facts", facts: [
                    TabFact(label: "Подключение", value: "Браузер (Alice)"),
                    TabFact(label: "Ключ браузера", value: "YWKM KTLR HZN7 PWC2", mono: true),
                    TabFact(label: "Ваш телефон", value: "B3DF 6SAX B3X2 OPHT", mono: true),
                    TabFact(label: "Проверено", value: "2 мин назад"),
                ]),
                TabBlock(type: "text", text: "Ассистент просит вход, ваш iPhone спрашивает подтверждение через Face\u{00A0}ID, и пароль идёт с телефона прямо в браузер. Подтвердить может только этот телефон."),
            ], actions: [TabAction(id: "disconnect", title: "Отключить", style: .destructive,
                                   confirm: "Отключить браузер от Сейфа?")],
                           lead: .symbol("done", tone: .success))
        default:
            return nil
        }
    }

    /// An action of the sample: what the module would answer (the app handles `copy`, `url` and `live` itself and
    /// never posts them); nil when the sample is off.
    func elementsAction(_ module: String, _ request: TabActionRequest) -> TabActionResult? {
        guard db.push.elements != nil, module == Self.elementsModule else { return nil }
        let toast: String
        var live: String?
        switch request.action {
        case "screen":
            // An older app posts the action: the module answers with the session to open.
            toast = "Откройте экран браузера в новом приложении"
            live = Self.elementsLive
        case "end": toast = "Сессия завершится через несколько секунд"
        case "reset": toast = "Профиль сброшен"
        case "delete": toast = "Файл удалён"
        case "clear": toast = "Данные сайта удалены"
        case "share": toast = "Ссылка действует 24 ч"
        case "unshare": toast = "Доступ закрыт"
        default: toast = "Готово"
        }
        return TabActionResult(document: elementsDocument(module), toast: toast, live: live)
    }
}

// MARK: The sessions admin's sample

extension FakeHub {
    /// The superadmin's workers of a module: `-fakeWorkers running|empty` stages them on the school module.
    public struct FakeWorkers: Sendable, Hashable {
        public var module: String
        public var limit: Int
        public var max: Int
        public var workers: [AdminWorker]
    }

    /// The school module declares workers: three sessions of two families (one stopping, one held), or none.
    public func offerWorkers(running: Bool, module: String = "school") {
        let t = now()
        let workers = running ? [
            AdminWorker(id: "w-0123456789abcdef", family: "Наша семья", person: "Alice", color: 1,
                        since: t.addingTimeInterval(-600), state: .running, holdUntil: t.addingTimeInterval(2400)),
            AdminWorker(id: "w-1123456789abcdef", family: "Брауны", person: "Carlos", color: 1,
                        since: t.addingTimeInterval(-240), state: .running),
            AdminWorker(id: "w-2123456789abcdef", family: "Брауны", person: "Dana", color: 4,
                        since: t.addingTimeInterval(-1320), state: .stopping),
        ] : []
        db.push.workers = FakeWorkers(module: module, limit: 3, max: 4, workers: workers)
    }

    /// The worker stops the fake hub received, oldest first.
    public func stoppedWorkers() -> [String] { db.push.stoppedWorkers }

    private func workers(_ moduleID: String) throws -> FakeWorkers {
        guard let w = db.push.workers, w.module == moduleID else {
            throw fail(404, "not_found", "the module declares no workers")
        }
        return w
    }

    public func adminWorkers(moduleID: String) async throws -> AdminWorkers {
        try await gate()
        try viewer(superadmin: true)
        let w = try workers(moduleID)
        return AdminWorkers(limit: w.limit, max: w.max, workers: w.workers)
    }

    public func setWorkerLimit(moduleID: String, limit: Int) async throws -> AdminWorkers {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        var w = try workers(moduleID)
        guard (1...w.max).contains(limit) else { throw fail(400, "invalid", "the limit must be 1 to \(w.max)") }
        w.limit = limit
        db.push.workers = w
        audit("module.workers.limit", target: moduleID)
        return AdminWorkers(limit: w.limit, max: w.max, workers: w.workers)
    }

    public func stopWorker(moduleID: String, id: String) async throws {
        try await gate()
        try viewer(superadmin: true, stepUp: true)
        var w = try workers(moduleID)
        guard let i = w.workers.firstIndex(where: { $0.id == id }) else { throw fail(404, "not_found", "no such worker") }
        w.workers[i].state = .stopping
        db.push.workers = w
        db.push.stoppedWorkers.append(id)
        audit("module.worker.stop", target: moduleID)
    }
}
