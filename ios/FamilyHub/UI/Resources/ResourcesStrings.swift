// Generated from the «Ресурсы» page's string spec; the words live in Resources/Resources.xcstrings.
import Foundation

// The words of the superadmin's «Ресурсы» page (DESIGN.md §8.7), its Admin row, its alerts and a module's block.
// Every string is in the `Resources` table (`Resources/Resources.xcstrings`).
extension L {
    enum Res {
        static var title: LocalizedStringResource {
            .init("res.title", defaultValue: "Resources", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Page title and the Admin row that opens it; also the header of a module's resources block. Short.")
        }

        static var tabOverview: LocalizedStringResource {
            .init("res.tab.overview", defaultValue: "Overview", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Sub-tab at the bottom: the server summary. Very short (one word).")
        }

        static var tabModules: LocalizedStringResource {
            .init("res.tab.modules", defaultValue: "Modules", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Sub-tab at the bottom: each module's memory and CPU. Very short (one word).")
        }

        static var tabDisk: LocalizedStringResource {
            .init("res.tab.disk", defaultValue: "Disk", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Sub-tab at the bottom: the server's disk; also the label of the disk bar. Very short (one word).")
        }

        static var tabFamilies: LocalizedStringResource {
            .init("res.tab.families", defaultValue: "Families", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Sub-tab at the bottom: disk space per family. Very short (one word).")
        }

        static var tabsLabel: LocalizedStringResource {
            .init("res.tabs.label", defaultValue: "Resource sections", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). VoiceOver label of the sub-tab bar.")
        }

        static func live(_ time: String, _ seconds: Int) -> LocalizedStringResource {
            .init("res.live", defaultValue: "Now · \(time) · updates every \(seconds) s", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Line under the title. The first placeholder is the sample's time (12:30:07), the second how many seconds between updates; 's' is the abbreviation of seconds.")
        }

        static func unitKB(_ number: String) -> LocalizedStringResource {
            .init("res.unit.kb", defaultValue: "\(number) KB", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A size in kilobytes. The placeholder is the number (0,4). Use your language's usual abbreviation.")
        }

        static func unitMB(_ number: String) -> LocalizedStringResource {
            .init("res.unit.mb", defaultValue: "\(number) MB", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A size in megabytes. The placeholder is the number (88, 8,5). Use your language's usual abbreviation.")
        }

        static func unitGB(_ number: String) -> LocalizedStringResource {
            .init("res.unit.gb", defaultValue: "\(number) GB", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A size in gigabytes. The placeholder is the number (2,7). Use your language's usual abbreviation.")
        }

        static var server: LocalizedStringResource {
            .init("res.server", defaultValue: "Server", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Card title: the whole machine the hub runs on.")
        }

        static func serverFacts(_ cores: Int, _ memory: String) -> LocalizedStringResource {
            .init("res.server.facts", defaultValue: "\(cores) cores · \(memory)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The server's facts at the card's top right. The first placeholder is the number of CPU cores, the second the memory size (7,8 GB).")
        }

        static var memory: LocalizedStringResource {
            .init("res.memory", defaultValue: "Memory", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Heading of the memory (RAM) bar and of the memory line of a module's block.")
        }

        static var cpu: LocalizedStringResource {
            .init("res.cpu", defaultValue: "CPU", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Heading of the processor bar and of the CPU line of a module's block.")
        }

        static func free(_ amount: String) -> LocalizedStringResource {
            .init("res.free", defaultValue: "\(amount) free", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). How much is free, at a bar's top right. The placeholder is a size (4,4 GB) or a percentage (85,7 %).")
        }

        static func of(_ total: String) -> LocalizedStringResource {
            .init("res.of", defaultValue: "of \(total)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). After the big number: of how much. The placeholder is a size (7,8 GB).")
        }

        static func ofCores(_ cores: Int) -> LocalizedStringResource {
            .init("res.of.cores", defaultValue: "of \(cores) cores", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). After the big CPU percentage: the share is of all the server's cores together. The placeholder is the number of cores.")
        }

        static var otherModules: LocalizedStringResource {
            .init("res.legend.otherModules", defaultValue: "Other modules", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Legend: the modules under 1 % of CPU, drawn as one segment of the CPU bar.")
        }

        static var other: LocalizedStringResource {
            .init("res.legend.other", defaultValue: "Other", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Legend: what the server holds besides the hub. Short.")
        }

        static var freeLegend: LocalizedStringResource {
            .init("res.legend.free", defaultValue: "Free", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Legend and line: the free part of a bar. Short.")
        }

        static var core: LocalizedStringResource {
            .init("res.core", defaultValue: "Hub core", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The hub's own containers (the hub, its database, the deployer, the tunnel, the builder), as one group.")
        }

        static var hubWhole: LocalizedStringResource {
            .init("res.hub.whole", defaultValue: "Whole hub", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Line and card heading: all of the hub's containers together.")
        }

        static func containers(_ count: Int) -> LocalizedStringResource {
            .init("res.containers", defaultValue: "\(count) containers", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). How many (Docker) containers. The placeholder is the number.")
        }

        static func onDisk(_ size: String) -> LocalizedStringResource {
            .init("res.onDisk", defaultValue: "\(size) on disk", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under the hub's memory and CPU: how much disk it takes. The placeholder is a size.")
        }

        static func cpuShort(_ share: String) -> LocalizedStringResource {
            .init("res.cpu.short", defaultValue: "CPU \(share)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A module's or container's CPU share, in a row. The placeholder is a percentage (10,5 %). Keep the abbreviation short.")
        }

        static var modulesHeader: LocalizedStringResource {
            .init("res.modules.header", defaultValue: "Modules · by memory", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Section header: the modules, sorted by memory.")
        }

        static var modulesFooter: LocalizedStringResource {
            .init("res.modules.footer", defaultValue: "Memory is without the file cache. CPU is a share of the whole server.", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Footer under the modules: how the numbers are measured.")
        }

        static var levelNear: LocalizedStringResource {
            .init("res.level.near", defaultValue: "close to the limit", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Warning words (amber) when a container uses 75 % or more of its own memory limit. Lowercase.")
        }

        static var levelCritical: LocalizedStringResource {
            .init("res.level.critical", defaultValue: "at the limit", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Warning words (red) when a container uses 90 % or more of its own memory limit. Lowercase.")
        }

        static func shareOf(_ share: String, _ limit: String) -> LocalizedStringResource {
            .init("res.share.of", defaultValue: "\(share) of \(limit)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A container's memory against its limit: '76 % of 2,0 GB'. The first placeholder is the percentage, the second the limit.")
        }

        static var noLimit: LocalizedStringResource {
            .init("res.noLimit", defaultValue: "no limit", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A container that has no memory limit of its own. Lowercase.")
        }

        static func uptime(_ duration: String) -> LocalizedStringResource {
            .init("res.uptime", defaultValue: "running \(duration)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). How long a container has been running. The placeholder is a short duration (5 min, 3 h).")
        }

        static func peak(_ size: String) -> LocalizedStringResource {
            .init("res.peak", defaultValue: "Peak in the last hour: \(size)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A container's highest memory in the last hour. The placeholder is a size.")
        }

        static func cache(_ size: String) -> LocalizedStringResource {
            .init("res.cache", defaultValue: "+ \(size) of build cache — the system takes it back when needed", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under the module builder: file cache it holds that the system frees when memory runs short. The placeholder is a size.")
        }

        static var roleMain: LocalizedStringResource {
            .init("res.role.main", defaultValue: "Service", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A module's main container.")
        }

        static func roleProcess(_ name: String) -> LocalizedStringResource {
            .init("res.role.process", defaultValue: "Background process · \(name)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A module's background process. The placeholder is the process's technical name.")
        }

        static var roleDB: LocalizedStringResource {
            .init("res.role.db", defaultValue: "Database", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A module's database container; also a part of a module's disk.")
        }

        static func roleWorker(_ person: String) -> LocalizedStringResource {
            .init("res.role.worker", defaultValue: "Session · \(person)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A module's session that runs for a person (a browser session, for example). The placeholder is the person's name.")
        }

        static var roleWorkerAnon: LocalizedStringResource {
            .init("res.role.worker.anon", defaultValue: "Session", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A module's session when the person is not known.")
        }

        static func roleTunnel(_ name: String) -> LocalizedStringResource {
            .init("res.role.tunnel", defaultValue: "Tunnel · \(name)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A VPN tunnel's container. The placeholder is the tunnel's technical name.")
        }

        static var roleBuilder: LocalizedStringResource {
            .init("res.role.builder", defaultValue: "Module builder", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The container that builds modules.")
        }

        static var serviceHub: LocalizedStringResource {
            .init("res.service.hub", defaultValue: "Hub", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The hub's own main container.")
        }

        static var serviceMongo: LocalizedStringResource {
            .init("res.service.mongo", defaultValue: "Hub database", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The hub's own database container; also its data on disk.")
        }

        static var serviceDeployer: LocalizedStringResource {
            .init("res.service.deployer", defaultValue: "Deployer", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The container that installs and runs the modules.")
        }

        static var serviceCloudflared: LocalizedStringResource {
            .init("res.service.cloudflared", defaultValue: "Cloudflare tunnel", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The container of the hub's Cloudflare tunnel (its way to the internet). Keep 'Cloudflare'.")
        }

        static func coreHeader(_ memory: String, _ cpu: String) -> LocalizedStringResource {
            .init("res.core.header", defaultValue: "Hub core · \(memory) · CPU \(cpu)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Section header of the hub's own containers. The placeholders are its memory and its CPU share.")
        }

        static func diskUpdated(_ when: String) -> LocalizedStringResource {
            .init("res.disk.updated", defaultValue: "Disk · updated \(when)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Line under the title on the disk sections. The placeholder is a relative time ('5 min ago', 'just now').")
        }

        static var justNow: LocalizedStringResource {
            .init("res.justNow", defaultValue: "just now", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A moment ago. Lowercase.")
        }

        static var used: LocalizedStringResource {
            .init("res.used", defaultValue: "Used", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Heading of the disk card: the used space.")
        }

        static func reclaimTitle(_ size: String) -> LocalizedStringResource {
            .init("res.reclaim.title", defaultValue: "You can free up \(size)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Card title on the disk section. The placeholder is an approximate size ('≈ 18 GB').")
        }

        static var reclaimText: LocalizedStringResource {
            .init("res.reclaim.text", defaultValue: "build cache and old images; rollbacks stay", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under the card title: what can go. Rollbacks = previous versions kept to go back to. Lowercase.")
        }

        static var reclaimButton: LocalizedStringResource {
            .init("res.reclaim.button", defaultValue: "Free up space", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Button that opens the sheet that frees disk space. Short.")
        }

        static var reclaimNothing: LocalizedStringResource {
            .init("res.reclaim.nothing", defaultValue: "Nothing to free up", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Card title when the hub holds nothing it no longer needs.")
        }

        static var reclaimNothingText: LocalizedStringResource {
            .init("res.reclaim.nothing.text", defaultValue: "the hub keeps only what it needs", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under 'Nothing to free up'. Lowercase.")
        }

        static func cleanedTitle(_ size: String) -> LocalizedStringResource {
            .init("res.cleaned.title", defaultValue: "Freed \(size)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Card title after the clean-up. The placeholder is a size.")
        }

        static func cleanedText(_ when: String) -> LocalizedStringResource {
            .init("res.cleaned.text", defaultValue: "\(when) · data and rollbacks are in place", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under 'Freed …'. The placeholder is when ('just now', '2 h ago').")
        }

        static var cleaningTitle: LocalizedStringResource {
            .init("res.cleaning.title", defaultValue: "Freeing up space…", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Card title while the clean-up runs; also the clean-up sheet's title while it runs.")
        }

        static var cleaningShow: LocalizedStringResource {
            .init("res.cleaning.show", defaultValue: "Show", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Button on the running clean-up's card: opens its progress. Short.")
        }

        static var kindBuildCache: LocalizedStringResource {
            .init("res.kind.buildCache", defaultValue: "Build cache", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A kind of disk use: caches of building the hub and its modules.")
        }

        static var kindImages: LocalizedStringResource {
            .init("res.kind.images", defaultValue: "Images", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A kind of disk use: container images (the programs' installed versions).")
        }

        static var kindData: LocalizedStringResource {
            .init("res.kind.data", defaultValue: "Data", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A kind of disk use: databases and files.")
        }

        static var kindFiles: LocalizedStringResource {
            .init("res.kind.files", defaultValue: "Files", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A kind of disk use: the hub's other files; also a part of a module's disk.")
        }

        static func kindBuildCacheSub(_ hub: String, _ builder: String) -> LocalizedStringResource {
            .init("res.kind.buildCache.sub", defaultValue: "hub builds \(hub) · module builder \(builder)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under 'Build cache'. The placeholders are sizes.")
        }

        static var kindImagesSub: LocalizedStringResource {
            .init("res.kind.images.sub", defaultValue: "with the previous versions for rollback", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under 'Images'. Lowercase.")
        }

        static func kindImagesSubDangling(_ size: String) -> LocalizedStringResource {
            .init("res.kind.images.sub.dangling", defaultValue: "with the previous versions for rollback; \(size) are leftovers of old builds", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under 'Images' when some are leftovers. The placeholder is a size. Lowercase.")
        }

        static func kindDataSub(_ modules: String, _ hub: String) -> LocalizedStringResource {
            .init("res.kind.data.sub", defaultValue: "modules \(modules) · hub database \(hub)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under 'Data': the modules' databases and files, and the hub's own database. The placeholders are sizes.")
        }

        static var otherOnServer: LocalizedStringResource {
            .init("res.otherOnServer", defaultValue: "Other on the server", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Line: disk space used by things that are not the hub.")
        }

        static var reserve: LocalizedStringResource {
            .init("res.reserve", defaultValue: "System reserve", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Line: disk space the system keeps for itself.")
        }

        static var itemBuildCache: LocalizedStringResource {
            .init("res.item.build_cache", defaultValue: "Hub build cache", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: the cache of building the hub's own images.")
        }

        static var itemBuilderCache: LocalizedStringResource {
            .init("res.item.builder_cache", defaultValue: "Module builder cache", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: the module builder's cache.")
        }

        static var itemImagesDangling: LocalizedStringResource {
            .init("res.item.images_dangling", defaultValue: "Leftover images from builds", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: images left over by builds, used by nothing.")
        }

        static var itemImagesStack: LocalizedStringResource {
            .init("res.item.images_stack", defaultValue: "Hub images", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: the hub's current images and one previous each, for rollback.")
        }

        static var itemImagesStackOld: LocalizedStringResource {
            .init("res.item.images_stack_old", defaultValue: "Old hub versions", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: the hub's older images.")
        }

        static var itemImagesStackOldReclaim: LocalizedStringResource {
            .init("res.item.images_stack_old.reclaim", defaultValue: "Old hub versions (but the last, kept for rollback)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). In the list of what the clean-up removes: the hub's older images; the newest of them stays.")
        }

        static var itemImagesDB: LocalizedStringResource {
            .init("res.item.images_db", defaultValue: "Database image", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: the image all the modules' databases run on.")
        }

        static var itemImagesBuilder: LocalizedStringResource {
            .init("res.item.images_builder", defaultValue: "Module builder image", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: the module builder's image.")
        }

        static var itemImagesModulesOld: LocalizedStringResource {
            .init("res.item.images_modules_old", defaultValue: "Old module images", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: module images older than the current and the previous one.")
        }

        static var itemDataHub: LocalizedStringResource {
            .init("res.item.data_hub", defaultValue: "Hub database", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: the hub's own data.")
        }

        static var itemFiles: LocalizedStringResource {
            .init("res.item.files", defaultValue: "Hub files", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk item: the hub's other files.")
        }

        static func itemReclaim(_ size: String) -> LocalizedStringResource {
            .init("res.item.reclaim", defaultValue: "can free up \(size)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under a disk item that the clean-up would shrink. The placeholder is a size. Lowercase.")
        }

        static var modulesOnDisk: LocalizedStringResource {
            .init("res.modulesOnDisk", defaultValue: "Modules on disk", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Section header: each module's disk space.")
        }

        static var modulesOnDiskFooter: LocalizedStringResource {
            .init("res.modulesOnDisk.footer", defaultValue: "Image — the module's current version and the previous one, for rollback.", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Footer under the modules on disk.")
        }

        static func diskImageShort(_ size: String) -> LocalizedStringResource {
            .init("res.disk.image.short", defaultValue: "image \(size)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Part of a module's disk summary. The placeholder is a size. Lowercase.")
        }

        static func diskDBShort(_ size: String) -> LocalizedStringResource {
            .init("res.disk.db.short", defaultValue: "database \(size)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Part of a module's disk summary. The placeholder is a size. Lowercase.")
        }

        static func diskFilesShort(_ size: String) -> LocalizedStringResource {
            .init("res.disk.files.short", defaultValue: "files \(size)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Part of a module's disk summary. The placeholder is a size. Lowercase.")
        }

        static var diskImage: LocalizedStringResource {
            .init("res.disk.image", defaultValue: "Image", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A part of a module's disk: its container image.")
        }

        static var diskImageSub: LocalizedStringResource {
            .init("res.disk.image.sub", defaultValue: "the current version and the previous one, for rollback", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under a module's 'Image'. Lowercase.")
        }

        static func coreOnDisk(_ size: String) -> LocalizedStringResource {
            .init("res.coreOnDisk", defaultValue: "Hub core on disk · \(size)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Section header: the hub's own disk items. The placeholder is their total size.")
        }

        static var familiesHeader: LocalizedStringResource {
            .init("res.families.header", defaultValue: "Families on disk", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Section header: disk space per family.")
        }

        static var familiesFooter: LocalizedStringResource {
            .init("res.families.footer", defaultValue: "The hub can't see families' data: each module reports how much it keeps for each family.", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Footer under the families.")
        }

        static func familiesMore(_ count: Int) -> LocalizedStringResource {
            .init("res.families.more", defaultValue: "\(count) more", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). After the first modules of a family's list: how many more modules. The placeholder is the number.")
        }

        static var familiesEmpty: LocalizedStringResource {
            .init("res.families.empty", defaultValue: "No module reports its size per family yet", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Shown instead of the families when no module reports.")
        }

        static var shared: LocalizedStringResource {
            .init("res.shared", defaultValue: "Shared, not any family's", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Line: disk space that belongs to no family.")
        }

        static var sharedSub: LocalizedStringResource {
            .init("res.shared.sub", defaultValue: "database service files, images, caches", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under 'Shared, not any family's'. Lowercase.")
        }

        static func notReporting(_ names: String) -> LocalizedStringResource {
            .init("res.notReporting", defaultValue: "Not reporting: \(names)", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Under the families: the modules that do not report their size per family. The placeholder is a list of module names.")
        }

        static func cleanTitle(_ size: String) -> LocalizedStringResource {
            .init("res.clean.title", defaultValue: "Free up \(size)?", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Title of the clean-up sheet. The placeholder is an approximate size ('≈ 18 GB').")
        }

        static var cleanLead: LocalizedStringResource {
            .init("res.clean.lead", defaultValue: "Only what the hub no longer needs goes:", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Line above the list of what the clean-up removes.")
        }

        static var cleanTotal: LocalizedStringResource {
            .init("res.clean.total", defaultValue: "Total", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The sum row of the clean-up's list.")
        }

        static var cleanKeeps: LocalizedStringResource {
            .init("res.clean.keeps", defaultValue: "Untouched: data, databases, module images — current and previous, for rollback.", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Line under the clean-up's list: what it never removes.")
        }

        static var cleanButton: LocalizedStringResource {
            .init("res.clean.button", defaultValue: "Free up", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). The clean-up sheet's main button (asks for Face ID). Short.")
        }

        static func cleanStepUp(_ size: String) -> LocalizedStringResource {
            .init("res.clean.stepup", defaultValue: "free up \(size) on the server's disk", table: "Resources",
                  comment: "Words after \"To\" in the Face ID prompt. The placeholder is an approximate size ('≈ 18 GB'). Lowercase.")
        }

        static var cleanBusy: LocalizedStringResource {
            .init("res.clean.busy", defaultValue: "A clean-up or an install is running. Try again in a minute.", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Shown when the clean-up can't start now.")
        }

        static var cleanDone: LocalizedStringResource {
            .init("res.clean.done", defaultValue: "Space freed", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Big words when the clean-up job ended well.")
        }

        static func alertMemory(_ share: String) -> LocalizedStringResource {
            .init("res.alert.memory", defaultValue: "Memory at \(share) of its limit", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). An alert on the Alerts page: a container uses most of its memory limit. The placeholder is a percentage (94 %).")
        }

        static var alertDiskTitle: LocalizedStringResource {
            .init("res.alert.disk.title", defaultValue: "Server disk", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Title of a disk alert on the Alerts page.")
        }

        static func alertDisk(_ share: String) -> LocalizedStringResource {
            .init("res.alert.disk", defaultValue: "Low on space · \(share) free", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A disk alert on the Alerts page. The placeholder is a percentage (8 %).")
        }

        static var allResources: LocalizedStringResource {
            .init("res.block.all", defaultValue: "All resources", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Row at the end of a module's resources block: opens the Resources page.")
        }

        static var unavailableTitle: LocalizedStringResource {
            .init("res.unavailable.title", defaultValue: "The deployer isn't answering", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Title when the numbers can't be read: the deployer (the part that runs the modules) is down.")
        }

        static var unavailableText: LocalizedStringResource {
            .init("res.unavailable.text", defaultValue: "The numbers come from the deployer. Try again in a minute.", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Text under 'The deployer isn't answering'.")
        }

        static var jobTitle: LocalizedStringResource {
            .init("res.job.title", defaultValue: "Freeing up space", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). Title of the clean-up job's progress sheet.")
        }

        static var stepClean: LocalizedStringResource {
            .init("res.step.clean", defaultValue: "Clean-up", table: "Resources",
                  comment: "On the superadmin's «Resources» page (server memory, CPU and disk of a self-hosted hub). A step of the clean-up job. Short.")
        }
    }
}
