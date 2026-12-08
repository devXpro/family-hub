// Generated from the Admin string table's source; the words live in Resources/Admin.xcstrings.
import Foundation

// The words of the Управление tab (IA §7). Keys are the web's i18n keys where the text is the same, `ios.admin.*` for
// the app's own. Every string is in the `Admin` table (`Resources/Admin.xcstrings`).
extension L {
    enum Admin {
        static var done: LocalizedStringResource {
            .init("common.done", defaultValue: "Done", table: "Admin",
                  comment: "Button that closes a sheet once its task is finished. Short.")
        }

        static var save: LocalizedStringResource {
            .init("common.save", defaultValue: "Save", table: "Admin",
                  comment: "Button that saves a form. Short.")
        }

        static var saved: LocalizedStringResource {
            .init("common.saved", defaultValue: "Saved", table: "Admin",
                  comment: "A short confirmation in a capsule after a form was saved.")
        }

        static var fieldRequired: LocalizedStringResource {
            .init("form.required", defaultValue: "Fill in this field", table: "Admin",
                  comment: "Error under a text field that was left empty.")
        }

        static var families: LocalizedStringResource {
            .init("admin.families", defaultValue: "Families", table: "Admin",
                  comment: "Section header on the Admin screen: the list of families on this hub.")
        }

        static var familiesFooter: LocalizedStringResource {
            .init("admin.families.footer", defaultValue: "Only names and counts here — the administrator never sees families' data.", table: "Admin",
                  comment: "Footer under the list of families on the Admin screen.")
        }

        static func familyPeople(_ count: Int) -> LocalizedStringResource {
            return .init(String.LocalizationValue("\(count) people"), table: "Admin",
                         comment: "Part of a family's subtitle: how many people it has. The placeholder is the number.")
        }

        static func familyServices(_ count: Int) -> LocalizedStringResource {
            if count == 0 {
                return .init("admin.family.services_zero", defaultValue: "no services", table: "Admin",
                             comment: "Part of a family's subtitle: how many services (modules) it has switched on. The placeholder is the number. Used when the number is zero.")
            }
            return .init(String.LocalizationValue("\(count) services"), table: "Admin",
                         comment: "Part of a family's subtitle: how many services (modules) it has switched on. The placeholder is the number.")
        }

        static func familySince(_ date: String) -> LocalizedStringResource {
            .init("admin.family.since", defaultValue: "since \(date)", table: "Admin",
                  comment: "Part of a family's subtitle: when it was created. The placeholder is a date.")
        }

        static var familyCreate: LocalizedStringResource {
            .init("admin.family.create", defaultValue: "Create a family", table: "Admin",
                  comment: "Row and sheet title: creates a new family and gives its owner an invite link.")
        }

        static var modules: LocalizedStringResource {
            .init("admin.modules", defaultValue: "Modules", table: "Admin",
                  comment: "Section header on the Admin screen: the installed modules (services).")
        }

        static var modulesInstall: LocalizedStringResource {
            .init("admin.modules.install", defaultValue: "Install a module", table: "Admin",
                  comment: "Row and button: opens the screen that installs a new module.")
        }

        static var modulesEmptyTitle: LocalizedStringResource {
            .init("admin.modules.empty.title", defaultValue: "No modules yet", table: "Admin",
                  comment: "Title shown when no module is installed.")
        }

        static var modulesEmptyText: LocalizedStringResource {
            .init("admin.modules.empty.text", defaultValue: "Install the first one: the school diary, the photo album, or your own.", table: "Admin",
                  comment: "Text shown when no module is installed.")
        }

        static var stateDeploying: LocalizedStringResource {
            .init("module.state.deploying", defaultValue: "Deploying", table: "Admin",
                  comment: "A module's state: it is being installed or updated right now. Short.")
        }

        static var stateRunning: LocalizedStringResource {
            .init("module.state.running", defaultValue: "Running", table: "Admin",
                  comment: "A module's state: it works. Short.")
        }

        static var stateStopped: LocalizedStringResource {
            .init("module.state.stopped", defaultValue: "Stopped", table: "Admin",
                  comment: "A module's state: it was stopped by the administrator. Short.")
        }

        static var stateFailed: LocalizedStringResource {
            .init("module.state.failed", defaultValue: "Failed", table: "Admin",
                  comment: "A module's state: it crashed. Short.")
        }

        static var moduleDown: LocalizedStringResource {
            .init("admin.module.down", defaultValue: "Not answering", table: "Admin",
                  comment: "A module's subtitle: it does not answer any family. Short.")
        }

        static func moduleAlerts(_ count: Int) -> LocalizedStringResource {
            return .init(String.LocalizationValue("Not working for \(count) families"), table: "Admin",
                         comment: "A module's subtitle: it does not work for this many families. The placeholder is the number.")
        }

        static func moduleEnabledIn(_ count: Int) -> LocalizedStringResource {
            if count == 0 {
                return .init("admin.module.enabled_in_zero", defaultValue: "not on anywhere", table: "Admin",
                             comment: "Part of a module's subtitle: how many families have it switched on. The placeholder is the number. Used when the number is zero.")
            }
            return .init(String.LocalizationValue("on in \(count) families"), table: "Admin",
                         comment: "Part of a module's subtitle: how many families have it switched on. The placeholder is the number.")
        }

        static var kept: LocalizedStringResource {
            .init("admin.kept", defaultValue: "Not installed, data kept", table: "Admin",
                  comment: "Section header: modules that were removed but whose data is still stored.")
        }

        static func keptRow(_ count: Int) -> LocalizedStringResource {
            return .init(String.LocalizationValue("data of \(count) families is kept"), table: "Admin",
                         comment: "Subtitle of a removed module whose data is kept. The placeholder is how many families' data.")
        }

        static var keptFooter: LocalizedStringResource {
            .init("admin.kept.footer", defaultValue: "These modules were removed with their data kept. Their families can't delete everything until you erase the data or install the module again.", table: "Admin",
                  comment: "Footer under the list of removed modules whose data is kept.")
        }

        static var system: LocalizedStringResource {
            .init("admin.system", defaultValue: "System", table: "Admin",
                  comment: "Section header on the Admin screen: alerts, allowed repositories and the log.")
        }

        static var alertsTitle: LocalizedStringResource {
            .init("alerts.title", defaultValue: "Alerts", table: "Admin",
                  comment: "Title of the screen with Telegram alerts and modules that do not work now; also a row.")
        }

        static var allowlistTitle: LocalizedStringResource {
            .init("allowlist.title", defaultValue: "Allowed repositories", table: "Admin",
                  comment: "Title of the screen listing the repositories modules may be installed from; also a row.")
        }

        static var auditTitle: LocalizedStringResource {
            .init("audit.admin.title", defaultValue: "Hub log", table: "Admin",
                  comment: "Title of the screen with the hub's administrative log; also a row.")
        }

        static func moduleTileLabel(_ name: String) -> LocalizedStringResource {
            .init("ios.admin.tile.module", defaultValue: "\(name) icon", table: "Admin",
                  comment: "VoiceOver label of a module's icon. The placeholder is the module's name.")
        }

        static var familyName: LocalizedStringResource {
            .init("admin.family.name", defaultValue: "Family name", table: "Admin",
                  comment: "Label of the field with the new family's name.")
        }

        static var familyNamePlaceholder: LocalizedStringResource {
            .init("onboarding.family.placeholder", defaultValue: "For example, The Smiths", table: "Admin",
                  comment: "Placeholder in the family name field: an example name.")
        }

        static var familyOwner: LocalizedStringResource {
            .init("admin.family.owner", defaultValue: "Owner", table: "Admin",
                  comment: "Label of the field with the name of the new family's owner.")
        }

        static var familyOwnerHint: LocalizedStringResource {
            .init("admin.family.owner.hint", defaultValue: "They get the link and become this family's owner.", table: "Admin",
                  comment: "Hint under the owner's name field.")
        }

        static var familyCreateButton: LocalizedStringResource {
            .init("admin.family.create.button", defaultValue: "Create and get the link", table: "Admin",
                  comment: "Button that creates the family and shows the invite link for its owner.")
        }

        static func familyCreated(_ family: String, _ name: String) -> LocalizedStringResource {
            .init("admin.family.created", defaultValue: "\(family) is created. Send the link — \(name) becomes its owner.", table: "Admin",
                  comment: "Shown above the invite link after a family was created. Placeholders: the family's name in quotes, the owner's name.")
        }

        static func familyShareText(_ family: String) -> LocalizedStringResource {
            .init("admin.family.share_text", defaultValue: "Your family \(family) on Family Hub is ready — open the link to join.", table: "Admin",
                  comment: "Text that goes with the invite link when it is shared. The placeholder is the family's name in quotes.")
        }

        static var inviteLink: LocalizedStringResource {
            .init("invite.link", defaultValue: "Invite link", table: "Admin",
                  comment: "Label of the field that shows an invite link.")
        }

        static var inviteQR: LocalizedStringResource {
            .init("invite.qr", defaultValue: "Invite QR code", table: "Admin",
                  comment: "VoiceOver label of the QR code of an invite link.")
        }

        static var inviteShare: LocalizedStringResource {
            .init("invite.share", defaultValue: "Share", table: "Admin",
                  comment: "Button that opens the system share sheet with the link. Short.")
        }

        static func inviteFootnote(_ time: String) -> LocalizedStringResource {
            .init("invite.footnote", defaultValue: "Single-use link, valid until \(time).", table: "Admin",
                  comment: "Footnote under an invite link. The placeholder is a date and time.")
        }

        static var stepFamilyCreate: LocalizedStringResource {
            .init("stepup.action.family_create", defaultValue: "create a family", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt (\"To create a family, confirm with Face ID\"). Lowercase, no full stop.")
        }

        static var familyPeopleTitle: LocalizedStringResource {
            .init("admin.family.people.title", defaultValue: "People", table: "Admin",
                  comment: "Row in a family's sheet: the number of people. Short.")
        }

        static var familyServicesTitle: LocalizedStringResource {
            .init("admin.family.services.title", defaultValue: "Services on", table: "Admin",
                  comment: "Row in a family's sheet: the number of services switched on. Short.")
        }

        static var familyCreatedAt: LocalizedStringResource {
            .init("admin.family.created_at", defaultValue: "Created", table: "Admin",
                  comment: "Row in a family's sheet: when the family was created. Short.")
        }

        static var familyPrivate: LocalizedStringResource {
            .init("admin.family.private", defaultValue: "You can't see the family's data: that's by design.", table: "Admin",
                  comment: "Footnote in a family's sheet.")
        }

        static var familyOwners: LocalizedStringResource {
            .init("admin.family.owners", defaultValue: "Owners", table: "Admin",
                  comment: "Section header in a family's sheet: the people who own the family.")
        }

        static var recoveryOwner: LocalizedStringResource {
            .init("recovery.owner", defaultValue: "Restore the owner's access", table: "Admin",
                  comment: "Subtitle of an owner's row: tapping it restores the owner's access.")
        }

        static func recoveryUntil(_ time: String) -> LocalizedStringResource {
            .init("recovery.until", defaultValue: "Recovery link · expires \(time)", table: "Admin",
                  comment: "Subtitle of an owner's row that has a live recovery link. The placeholder is a relative time like \"in 20 hours\".")
        }

        static var recoveryOwnerFooter: LocalizedStringResource {
            .init("recovery.owner.footer", defaultValue: "For an owner who lost every passkey. The link signs in as that owner, and the family's log shows it.", table: "Admin",
                  comment: "Footer under the list of a family's owners.")
        }

        static func recoveryOpenLabel(_ name: String) -> LocalizedStringResource {
            .init("recovery.open.label", defaultValue: "Restore access: \(name)", table: "Admin",
                  comment: "VoiceOver label of an owner's row. The placeholder is the person's name.")
        }

        static var familyOwn: LocalizedStringResource {
            .init("admin.family.own", defaultValue: "This is your own family. Delete it from inside: Family → Delete everything.", table: "Admin",
                  comment: "Footnote shown instead of the delete button for the administrator's own family. Names the Family tab and its Delete everything row.")
        }

        static func familyDeleteType(_ family: String) -> LocalizedStringResource {
            .init("admin.family.delete.type", defaultValue: "To delete, type the name: \(family)", table: "Admin",
                  comment: "Label of the field where the administrator types the family's name to confirm deleting it.")
        }

        static var familyDelete: LocalizedStringResource {
            .init("admin.family.delete", defaultValue: "Delete the family and all its data", table: "Admin",
                  comment: "Destructive button that deletes a family with everything in it.")
        }

        static func familyDeleted(_ family: String) -> LocalizedStringResource {
            .init("admin.family.deleted", defaultValue: "\(family) deleted", table: "Admin",
                  comment: "Confirmation capsule after a family was deleted. The placeholder is the family's name in quotes.")
        }

        static func stepFamilyDelete(_ family: String) -> LocalizedStringResource {
            .init("stepup.action.family_delete", defaultValue: "delete the \(family) family", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. The placeholder is the family's name in quotes. Lowercase.")
        }

        static var recoveryTitle: LocalizedStringResource {
            .init("recovery.title", defaultValue: "Restore access", table: "Admin",
                  comment: "Title of the sheet that restores a person's access with a one-time link. Also its button.")
        }

        static func recoveryText(_ name: String) -> LocalizedStringResource {
            .init("recovery.text", defaultValue: "\(name) gets a new sign-in link. When it's opened:", table: "Admin",
                  comment: "Introduces the list of what happens when a recovery link is opened. The placeholder is the person's name.")
        }

        static var recoveryConsequences: LocalizedStringResource {
            .init("recovery.consequences", defaultValue: "What happens", table: "Admin",
                  comment: "VoiceOver label of the list of consequences of a recovery link.")
        }

        static func recoveryWipe(_ name: String) -> LocalizedStringResource {
            .init("recovery.consequence.wipe", defaultValue: "\(name): every old passkey and session is removed, on every device.", table: "Admin",
                  comment: "A consequence of restoring access. The placeholder is the person's name.")
        }

        static var recoveryKeep: LocalizedStringResource {
            .init("recovery.consequence.keep", defaultValue: "The account, role, access term, permissions and ChatGPT and Claude connections stay.", table: "Admin",
                  comment: "A consequence of restoring access: what is kept.")
        }

        static var recoveryOnce: LocalizedStringResource {
            .init("recovery.consequence.once", defaultValue: "The link works once, for 24 hours. A new link replaces the previous one.", table: "Admin",
                  comment: "A consequence of restoring access: how long the link lives.")
        }

        static func recoveryLog(_ name: String) -> LocalizedStringResource {
            .init("recovery.consequence.log", defaultValue: "It goes into the family's log, and \(name) will see who restored the access and when.", table: "Admin",
                  comment: "A consequence of restoring access. The placeholder is the person's name.")
        }

        static func recoveryHand(_ name: String) -> LocalizedStringResource {
            .init("recovery.consequence.hand", defaultValue: "Hand it over in person: whoever opens it signs in as \(name).", table: "Admin",
                  comment: "A warning about the recovery link. The placeholder is the person's name.")
        }

        static var recoveryCreate: LocalizedStringResource {
            .init("recovery.create", defaultValue: "Create a recovery link", table: "Admin",
                  comment: "Filled button that creates the recovery link.")
        }

        static var recoveryReplace: LocalizedStringResource {
            .init("recovery.replace", defaultValue: "Create a new link", table: "Admin",
                  comment: "Button that replaces a live recovery link with a new one.")
        }

        static var recoveryRevoke: LocalizedStringResource {
            .init("recovery.revoke", defaultValue: "Revoke the link", table: "Admin",
                  comment: "Red button that cancels a live recovery link.")
        }

        static var recoveryRevokeShort: LocalizedStringResource {
            .init("account.invite.revoke", defaultValue: "Revoke", table: "Admin",
                  comment: "Short button on an owner's row that cancels the live recovery link.")
        }

        static func recoveryRevokeConfirm(_ name: String) -> LocalizedStringResource {
            .init("ios.recovery.revoke.confirm", defaultValue: "Revoke the recovery link for \(name)?", table: "Admin",
                  comment: "Title of the confirmation dialog before a recovery link is cancelled. The placeholder is the person's name.")
        }

        static var recoveryRevoked: LocalizedStringResource {
            .init("recovery.revoked", defaultValue: "Recovery link revoked", table: "Admin",
                  comment: "Confirmation capsule after a recovery link was cancelled.")
        }

        static func recoveryLive(_ time: String, _ by: String) -> LocalizedStringResource {
            .init("recovery.live", defaultValue: "A link is waiting already: it expires \(time), made by \(by). A new one replaces it.", table: "Admin",
                  comment: "Shown when a recovery link already exists. Placeholders: a relative time, and the name of whoever made it.")
        }

        static func recoveryReady(_ name: String) -> LocalizedStringResource {
            .init("recovery.ready", defaultValue: "Hand the link over in person or show the QR code: \(name) opens it on their own device.", table: "Admin",
                  comment: "Shown above the recovery link once it exists. The placeholder is the person's name.")
        }

        static func recoveryShareText(_ name: String) -> LocalizedStringResource {
            .init("recovery.share_text", defaultValue: "\(name), here is your link to sign in again. It works once.", table: "Admin",
                  comment: "Text that goes with the recovery link when it is shared. The placeholder is the person's name.")
        }

        static func recoveryFootnote(_ name: String) -> LocalizedStringResource {
            .init("recovery.footnote", defaultValue: "Single-use. Hand it over in person: whoever opens it signs in as \(name).", table: "Admin",
                  comment: "Footnote under the recovery link. The placeholder is the person's name.")
        }

        static var recoveryQR: LocalizedStringResource {
            .init("recovery.qr", defaultValue: "Recovery link QR code", table: "Admin",
                  comment: "VoiceOver label of the QR code of a recovery link.")
        }

        static var recoveryLink: LocalizedStringResource {
            .init("recovery.link", defaultValue: "Recovery link", table: "Admin",
                  comment: "Label of the field that shows the recovery link.")
        }

        static var linkExpired: LocalizedStringResource {
            .init("link.expired", defaultValue: "The link has expired", table: "Admin",
                  comment: "Shown instead of the time left once a one-time link has expired.")
        }

        static func linkLeft(_ time: String) -> LocalizedStringResource {
            .init("link.left", defaultValue: "Valid for \(time) more", table: "Admin",
                  comment: "Time left on a one-time link. The placeholder is a duration like \"23 hr 59 min\".")
        }

        static func stepRecovery(_ name: String) -> LocalizedStringResource {
            .init("stepup.action.recovery", defaultValue: "restore access (\(name))", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. The placeholder is the person's name. Lowercase.")
        }

        static func keptWipeTitle(_ module: String) -> LocalizedStringResource {
            .init("admin.kept.wipe.title", defaultValue: "Erase the data of \(module)", table: "Admin",
                  comment: "Title of the sheet that erases the stored data of a removed module. The placeholder is the module's id in quotes.")
        }

        static func keptWipeText(_ module: String) -> LocalizedStringResource {
            .init("admin.kept.wipe.text", defaultValue: "\(module) isn't installed any more, but the data of every family in it is still on the server. Erasing it lets those families delete everything; this can't be undone. To keep the data, install \(module) again instead.", table: "Admin",
                  comment: "Explains what erasing a removed module's data does. The placeholder is the module's id in quotes.")
        }

        static func keptWipeType(_ id: String) -> LocalizedStringResource {
            .init("admin.kept.wipe.type", defaultValue: "To erase, type the module's id: \(id)", table: "Admin",
                  comment: "Label of the field where the administrator types the module's id to confirm. The placeholder is the id.")
        }

        static var keptWipeButton: LocalizedStringResource {
            .init("admin.kept.wipe.button", defaultValue: "Erase the data", table: "Admin",
                  comment: "Destructive button that erases a removed module's data.")
        }

        static func keptWiped(_ module: String) -> LocalizedStringResource {
            .init("admin.kept.wiped", defaultValue: "The data of \(module) is erased", table: "Admin",
                  comment: "Confirmation capsule after data was erased. The placeholder is the module's id in quotes.")
        }

        static var keptInstall: LocalizedStringResource {
            .init("admin.kept.install", defaultValue: "Install again", table: "Admin",
                  comment: "Plain button that installs a removed module again instead of erasing its data.")
        }

        static func stepWipe(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.wipe", defaultValue: "erase the data of \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. The placeholder is the module's name in quotes. Lowercase.")
        }

        static var deployTitle: LocalizedStringResource {
            .init("deploy.title", defaultValue: "New module", table: "Admin",
                  comment: "Title of the screen that installs a module.")
        }

        static func deployUpdateTitle(_ module: String) -> LocalizedStringResource {
            .init("deploy.update.title", defaultValue: "Update \(module)", table: "Admin",
                  comment: "Title of the screen that updates a module. The placeholder is the module's name in quotes.")
        }

        static var deployIntro: LocalizedStringResource {
            .init("deploy.intro", defaultValue: "A module is a repo with hub-module.yaml and a Dockerfile at its root. The hub builds and checks it before it runs.", table: "Admin",
                  comment: "Intro text above the repository field. File names stay as they are.")
        }

        static var deployRepo: LocalizedStringResource {
            .init("deploy.repo", defaultValue: "Repository", table: "Admin",
                  comment: "Label of the field with the GitHub repository.")
        }

        static var deployRepoInvalid: LocalizedStringResource {
            .init("deploy.repo.invalid", defaultValue: "Enter a GitHub repo: owner/name or a link.", table: "Admin",
                  comment: "Error under the repository field.")
        }

        static var deployRef: LocalizedStringResource {
            .init("deploy.ref", defaultValue: "Branch, tag or commit", table: "Admin",
                  comment: "Label of the field with the git branch, tag or commit.")
        }

        static var deployRefHint: LocalizedStringResource {
            .init("deploy.ref.hint", defaultValue: "The hub pins the exact commit.", table: "Admin",
                  comment: "Hint under the branch field.")
        }

        static var deployCheck: LocalizedStringResource {
            .init("deploy.check", defaultValue: "Check", table: "Admin",
                  comment: "Button that makes the hub read and check the module's repository.")
        }

        static var deployPlanning: LocalizedStringResource {
            .init("deploy.planning", defaultValue: "Reading the manifest and checking the Dockerfile…", table: "Admin",
                  comment: "Shown while the hub reads a repository.")
        }

        static var deployPlanningSlow: LocalizedStringResource {
            .init("deploy.planning.slow", defaultValue: "the hub is fetching the repo; this can take a few minutes", table: "Admin",
                  comment: "Shown when reading a repository takes more than ten seconds.")
        }

        static var deployNotAllowedTitle: LocalizedStringResource {
            .init("deploy.not_allowed.title", defaultValue: "This repo isn't allowed", table: "Admin",
                  comment: "Title when the hub refuses a repository that is not on its allowed list.")
        }

        static func deployNotAllowedText(_ pattern: String) -> LocalizedStringResource {
            .init("deploy.not_allowed.text", defaultValue: "The hub installs modules only from allowed repos. Add it on the server: `docker compose exec deployer deployer allow add \(pattern)`", table: "Admin",
                  comment: "Explains the refusal. The text between backticks is a command: keep it exactly, backticks included.")
        }

        static var deployEdit: LocalizedStringResource {
            .init("deploy.edit", defaultValue: "Change the source", table: "Admin",
                  comment: "Button that goes back to the repository form.")
        }

        static var deployInstalled: LocalizedStringResource {
            .init("deploy.installed", defaultValue: "The latest version is already installed", table: "Admin",
                  comment: "Shown when the checked version is the one that already runs.")
        }

        static var deployProblems: LocalizedStringResource {
            .init("deploy.problems", defaultValue: "Findings", table: "Admin",
                  comment: "Section header: problems the hub found in a module (red ones block the install).")
        }

        static var deployInside: LocalizedStringResource {
            .init("deploy.inside", defaultValue: "What's inside", table: "Admin",
                  comment: "Section header: what the module contains.")
        }

        static var deployCommit: LocalizedStringResource {
            .init("deploy.commit", defaultValue: "Commit", table: "Admin",
                  comment: "Row: the git commit that would be installed.")
        }

        static var deployTools: LocalizedStringResource {
            .init("deploy.tools", defaultValue: "Assistant tools", table: "Admin",
                  comment: "Row: how many tools the module gives to AI assistants.")
        }

        static func deployToolsSplit(_ reads: Int, _ writes: Int) -> LocalizedStringResource {
            .init("deploy.tools.split", defaultValue: "read: \(reads) · change: \(writes)", table: "Admin",
                  comment: "Subtitle of the tools row: how many tools only read and how many change data.")
        }

        static var deployStorage: LocalizedStringResource {
            .init("deploy.storage", defaultValue: "Data", table: "Admin",
                  comment: "Row: where the module keeps its data.")
        }

        static var deployStorageVolume: LocalizedStringResource {
            .init("deploy.storage.volume", defaultValue: "its own /data folder", table: "Admin",
                  comment: "The module keeps files in its own folder. /data stays as it is.")
        }

        static func deployStorageDB(_ db: String) -> LocalizedStringResource {
            .init("deploy.storage.db", defaultValue: "a \(db) database", table: "Admin",
                  comment: "The module uses a database. The placeholder is the database's name.")
        }

        static var deployProcesses: LocalizedStringResource {
            .init("deploy.processes", defaultValue: "Background processes", table: "Admin",
                  comment: "Row: background processes the module runs.")
        }

        static var deployEgress: LocalizedStringResource {
            .init("deploy.egress", defaultValue: "Internet access", table: "Admin",
                  comment: "Row: which internet hosts the module may reach.")
        }

        static var deploySetup: LocalizedStringResource {
            .init("deploy.setup", defaultValue: "Setup for families", table: "Admin",
                  comment: "Row: what each family has to fill in to use the module.")
        }

        static var deployNone: LocalizedStringResource {
            .init("deploy.none", defaultValue: "none", table: "Admin",
                  comment: "Value of a row that has nothing to list. Lowercase.")
        }

        static var deploySecrets: LocalizedStringResource {
            .init("deploy.secrets", defaultValue: "Module secrets", table: "Admin",
                  comment: "Section header: secret values the module needs.")
        }

        static var deploySecretsNew: LocalizedStringResource {
            .init("deploy.secrets.new", defaultValue: "Only the module gets them. You can set them later too.", table: "Admin",
                  comment: "Footer under the secret fields of a new module.")
        }

        static var deploySecretsUpdate: LocalizedStringResource {
            .init("deploy.secrets.update", defaultValue: "An empty field keeps the current value.", table: "Admin",
                  comment: "Footer under the secret fields when a module is updated.")
        }

        static func deployOtherID(_ id: String) -> LocalizedStringResource {
            .init("deploy.other_id", defaultValue: "The manifest names another module: \(id). That one gets installed, not this one.", table: "Admin",
                  comment: "Warning when the repository holds a module with another id. The placeholder is that id.")
        }

        static func deployInstallButton(_ module: String) -> LocalizedStringResource {
            .init("deploy.install.button", defaultValue: "Install \(module)", table: "Admin",
                  comment: "Filled button that installs the module. The placeholder is its name in quotes.")
        }

        static func deployUpdateButton(_ module: String) -> LocalizedStringResource {
            .init("deploy.update.button", defaultValue: "Update \(module)", table: "Admin",
                  comment: "Filled button that updates the module. The placeholder is its name in quotes.")
        }

        static var deployBlocked: LocalizedStringResource {
            .init("deploy.blocked", defaultValue: "Fix the findings marked red first.", table: "Admin",
                  comment: "Shown under a disabled install button.")
        }

        static func deployJobInstalling(_ module: String) -> LocalizedStringResource {
            .init("deploy.job.installing", defaultValue: "Installing \(module). It takes a couple of minutes — you can close this page.", table: "Admin",
                  comment: "Shown while a module is being installed. The placeholder is its name in quotes.")
        }

        static func deployJobUpdating(_ module: String) -> LocalizedStringResource {
            .init("deploy.job.updating", defaultValue: "Updating \(module). The old version keeps working until the new one passes its checks.", table: "Admin",
                  comment: "Shown while a module is being updated. The placeholder is its name in quotes.")
        }

        static func deployJobInstalled(_ module: String) -> LocalizedStringResource {
            .init("deploy.job.installed", defaultValue: "\(module) is installed", table: "Admin",
                  comment: "Success message after an install. The placeholder is the module's name in quotes.")
        }

        static func deployJobUpdated(_ module: String) -> LocalizedStringResource {
            .init("deploy.job.updated", defaultValue: "\(module) is updated", table: "Admin",
                  comment: "Success message after an update. The placeholder is the module's name in quotes.")
        }

        static var deployJobOpen: LocalizedStringResource {
            .init("deploy.job.open", defaultValue: "Open the module", table: "Admin",
                  comment: "Filled button shown after a successful install.")
        }

        static var deployJobNext: LocalizedStringResource {
            .init("deploy.job.next", defaultValue: "Check which families can use it.", table: "Admin",
                  comment: "Hint under the Open the module button.")
        }

        static func stepInstall(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.install", defaultValue: "install \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. The placeholder is the module's name in quotes. Lowercase.")
        }

        static func stepUpdate(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.update", defaultValue: "update \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. The placeholder is the module's name in quotes. Lowercase.")
        }

        static var jobQueued: LocalizedStringResource {
            .init("job.queued", defaultValue: "Waiting in line…", table: "Admin",
                  comment: "Shown while a job waits for its turn.")
        }

        static var jobWaiting: LocalizedStringResource {
            .init("job.waiting", defaultValue: "Starting…", table: "Admin",
                  comment: "Shown before the first step of a job is known.")
        }

        static var jobNotRun: LocalizedStringResource {
            .init("job.not_run", defaultValue: "not run", table: "Admin",
                  comment: "Under a step that never ran because an earlier step failed. Lowercase.")
        }

        static func jobFailedStep(_ step: String) -> LocalizedStringResource {
            .init("job.failed.step", defaultValue: "Failed at “\(step)”.", table: "Admin",
                  comment: "Shown when a job failed. The placeholder is the name of the step that failed.")
        }

        static var jobFailed: LocalizedStringResource {
            .init("job.failed", defaultValue: "That didn't work.", table: "Admin",
                  comment: "Shown when a job failed and the step is unknown.")
        }

        static var jobLog: LocalizedStringResource {
            .init("job.log", defaultValue: "Build log", table: "Admin",
                  comment: "Title of the collapsible technical log of a job.")
        }

        static var step_fetch: LocalizedStringResource {
            .init("job.step.fetch", defaultValue: "Fetching the code", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_resolve: LocalizedStringResource {
            .init("job.step.resolve", defaultValue: "Finding the commit", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_check: LocalizedStringResource {
            .init("job.step.check", defaultValue: "Checking the module", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_build: LocalizedStringResource {
            .init("job.step.build", defaultValue: "Building the image", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_sandbox: LocalizedStringResource {
            .init("job.step.sandbox", defaultValue: "Testing in a sandbox", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_swap: LocalizedStringResource {
            .init("job.step.swap", defaultValue: "Switching to the new version", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_health: LocalizedStringResource {
            .init("job.step.health", defaultValue: "Waiting for the module to answer", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_start: LocalizedStringResource {
            .init("job.step.start", defaultValue: "Starting", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_stop: LocalizedStringResource {
            .init("job.step.stop", defaultValue: "Stopping", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_remove: LocalizedStringResource {
            .init("job.step.remove", defaultValue: "Removing", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_wipe: LocalizedStringResource {
            .init("job.step.wipe", defaultValue: "Erasing the data", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static var step_rollback: LocalizedStringResource {
            .init("job.step.rollback", defaultValue: "Restoring the previous version", table: "Admin",
                  comment: "A step of an install, update or removal job, shown in a list of steps.")
        }

        static func title_deploy(_ module: String) -> LocalizedStringResource {
            .init("job.title.deploy", defaultValue: "Installing \(module)", table: "Admin",
                  comment: "Title of the sheet that shows a job. The placeholder is the module's name in quotes.")
        }

        static func title_remove(_ module: String) -> LocalizedStringResource {
            .init("job.title.remove", defaultValue: "Removing \(module)", table: "Admin",
                  comment: "Title of the sheet that shows a job. The placeholder is the module's name in quotes.")
        }

        static func title_rollback(_ module: String) -> LocalizedStringResource {
            .init("job.title.rollback", defaultValue: "Rolling back \(module)", table: "Admin",
                  comment: "Title of the sheet that shows a job. The placeholder is the module's name in quotes.")
        }

        static func title_start(_ module: String) -> LocalizedStringResource {
            .init("job.title.start", defaultValue: "Starting \(module)", table: "Admin",
                  comment: "Title of the sheet that shows a job. The placeholder is the module's name in quotes.")
        }

        static func title_stop(_ module: String) -> LocalizedStringResource {
            .init("job.title.stop", defaultValue: "Stopping \(module)", table: "Admin",
                  comment: "Title of the sheet that shows a job. The placeholder is the module's name in quotes.")
        }

        static func title_wipe(_ module: String) -> LocalizedStringResource {
            .init("job.title.wipe", defaultValue: "Erasing the data of \(module)", table: "Admin",
                  comment: "Title of the sheet that shows a job. The placeholder is the module's name in quotes.")
        }

        static func done_deploy(_ module: String) -> LocalizedStringResource {
            .init("job.done.deploy", defaultValue: "\(module) is installed", table: "Admin",
                  comment: "Success message after a job. The placeholder is the module's name in quotes.")
        }

        static func done_remove(_ module: String) -> LocalizedStringResource {
            .init("job.done.remove", defaultValue: "\(module) is removed", table: "Admin",
                  comment: "Success message after a job. The placeholder is the module's name in quotes.")
        }

        static func done_rollback(_ module: String) -> LocalizedStringResource {
            .init("job.done.rollback", defaultValue: "\(module) is back on the previous version", table: "Admin",
                  comment: "Success message after a job. The placeholder is the module's name in quotes.")
        }

        static func done_start(_ module: String) -> LocalizedStringResource {
            .init("job.done.start", defaultValue: "\(module) is running", table: "Admin",
                  comment: "Success message after a job. The placeholder is the module's name in quotes.")
        }

        static func done_stop(_ module: String) -> LocalizedStringResource {
            .init("job.done.stop", defaultValue: "\(module) is stopped", table: "Admin",
                  comment: "Success message after a job. The placeholder is the module's name in quotes.")
        }

        static func done_wipe(_ module: String) -> LocalizedStringResource {
            .init("job.done.wipe", defaultValue: "The data of \(module) is erased", table: "Admin",
                  comment: "Success message after a job. The placeholder is the module's name in quotes.")
        }

        static func moduleVersion(_ version: String) -> LocalizedStringResource {
            .init("module.version", defaultValue: "Version \(version)", table: "Admin",
                  comment: "Header of a module: its version. The placeholder is the version number.")
        }

        static func moduleSince(_ date: String) -> LocalizedStringResource {
            .init("module.since", defaultValue: "since \(date)", table: "Admin",
                  comment: "Header of a module: since when this version runs. The placeholder is a date.")
        }

        static func moduleFailedTitle(_ module: String) -> LocalizedStringResource {
            .init("module.failed.title", defaultValue: "\(module) has crashed", table: "Admin",
                  comment: "Title of the card shown when a module crashed. The placeholder is its name in quotes.")
        }

        static var moduleFailedText: LocalizedStringResource {
            .init("module.failed.text", defaultValue: "The hub can't reach it. Try starting it again.", table: "Admin",
                  comment: "Text of the card shown when a module crashed.")
        }

        static var moduleAlertsHeader: LocalizedStringResource {
            .init("module.alerts", defaultValue: "Not working for families", table: "Admin",
                  comment: "Section header in a module: the families it does not work for.")
        }

        static var moduleAlertsDown: LocalizedStringResource {
            .init("module.alerts.down", defaultValue: "The module answers no family", table: "Admin",
                  comment: "Row: the module answers none of the families.")
        }

        static func alertsSince(_ time: String) -> LocalizedStringResource {
            .init("alerts.since", defaultValue: "since \(time)", table: "Admin",
                  comment: "Since when something does not work. The placeholder is a date and time.")
        }

        static var alertsFooter: LocalizedStringResource {
            .init("alerts.footer", defaultValue: "Only the module, the family's id and the time: the hub keeps no names and no details.", table: "Admin",
                  comment: "Footer under the list of alerts.")
        }

        static var moduleSource: LocalizedStringResource {
            .init("module.source", defaultValue: "Source", table: "Admin",
                  comment: "Section header in a module: where it was installed from.")
        }

        static var moduleRepo: LocalizedStringResource {
            .init("module.repo", defaultValue: "Repository", table: "Admin",
                  comment: "Row: the module's repository.")
        }

        static var modulePath: LocalizedStringResource {
            .init("module.path", defaultValue: "Folder", table: "Admin",
                  comment: "Row: the folder inside the repository a module was installed from (old installs only).")
        }

        static var moduleCommit: LocalizedStringResource {
            .init("module.commit", defaultValue: "Commit", table: "Admin",
                  comment: "Row: the git commit that runs.")
        }

        static var moduleDeployed: LocalizedStringResource {
            .init("module.deployed", defaultValue: "Deployed", table: "Admin",
                  comment: "Row: when the module was installed or updated.")
        }

        static var moduleAccess: LocalizedStringResource {
            .init("module.access", defaultValue: "Access", table: "Admin",
                  comment: "Section header in a module: who may use it.")
        }

        static var moduleVisibility: LocalizedStringResource {
            .init("module.visibility", defaultValue: "Who can use it", table: "Admin",
                  comment: "Row and sheet title: which families may switch the module on.")
        }

        static var moduleVisibilityAll: LocalizedStringResource {
            .init("module.visibility.all", defaultValue: "All families", table: "Admin",
                  comment: "Value of the access row, and a switch: every family.")
        }

        static func moduleVisibilitySome(_ count: Int) -> LocalizedStringResource {
            if count == 0 {
                return .init("module.visibility.some_zero", defaultValue: "no one", table: "Admin",
                             comment: "Value of the access row: the module is open to this many families. The placeholder is the number. Used when the number is zero.")
            }
            return .init(String.LocalizationValue("\(count) families"), table: "Admin",
                         comment: "Value of the access row: the module is open to this many families. The placeholder is the number.")
        }

        static var moduleVisibilityFooter: LocalizedStringResource {
            .init("module.visibility.footer", defaultValue: "Each family's owner still decides whether to switch it on.", table: "Admin",
                  comment: "Footer under the All families switch.")
        }

        static var moduleVisibilityFamilies: LocalizedStringResource {
            .init("module.visibility.families", defaultValue: "Families", table: "Admin",
                  comment: "Section header: the list of families to choose from.")
        }

        static var moduleEnabledInRow: LocalizedStringResource {
            .init("module.enabled_in", defaultValue: "On in families", table: "Admin",
                  comment: "Row: in how many families the module is switched on.")
        }

        static var moduleManage: LocalizedStringResource {
            .init("module.manage", defaultValue: "Manage", table: "Admin",
                  comment: "Section header in a module: update, secrets, stop, roll back.")
        }

        static var moduleUpdate: LocalizedStringResource {
            .init("module.update", defaultValue: "Update", table: "Admin",
                  comment: "Row that opens the update screen of a module.")
        }

        static func moduleUpdateTo(_ from: String, _ to: String) -> LocalizedStringResource {
            .init("module.update.to", defaultValue: "Update: \(from) → \(to)", table: "Admin",
                  comment: "Row: an update is available. Placeholders: the installed and the new version.")
        }

        static var moduleUpdateNews: LocalizedStringResource {
            .init("module.update.news", defaultValue: "What's new", table: "Admin",
                  comment: "Link to the release notes of the new version.")
        }

        static func moduleUpdateLatest(_ version: String) -> LocalizedStringResource {
            .init("module.update.latest", defaultValue: "The latest version, \(version), is installed", table: "Admin",
                  comment: "Row: no update is needed. The placeholder is the version.")
        }

        static func moduleUpdateLatestCommit(_ commit: String) -> LocalizedStringResource {
            .init("module.update.latest_commit", defaultValue: "The latest version is installed (commit \(commit))", table: "Admin",
                  comment: "Row: no update is needed. The placeholder is the short commit.")
        }

        static var moduleUpdateCheck: LocalizedStringResource {
            .init("module.update.check", defaultValue: "Check again", table: "Admin",
                  comment: "Small button that asks the repository for new versions again.")
        }

        static var moduleSecrets: LocalizedStringResource {
            .init("module.secrets", defaultValue: "Secrets", table: "Admin",
                  comment: "Row that opens the module's secrets.")
        }

        static var moduleStop: LocalizedStringResource {
            .init("module.stop", defaultValue: "Stop", table: "Admin",
                  comment: "Row and button that stops a module.")
        }

        static var moduleStart: LocalizedStringResource {
            .init("module.start", defaultValue: "Start", table: "Admin",
                  comment: "Row and button that starts a module.")
        }

        static func moduleStopConfirm(_ module: String) -> LocalizedStringResource {
            .init("module.stop.confirm", defaultValue: "Stop \(module)?", table: "Admin",
                  comment: "Title of a confirmation dialog. The placeholder is the module's name in quotes.")
        }

        static var moduleStopText: LocalizedStringResource {
            .init("module.stop.text", defaultValue: "While it's stopped, the families' assistants can't use it.", table: "Admin",
                  comment: "Text of the confirmation dialog before stopping a module.")
        }

        static func moduleStartConfirm(_ module: String) -> LocalizedStringResource {
            .init("module.start.confirm", defaultValue: "Start \(module)?", table: "Admin",
                  comment: "Title of a confirmation dialog. The placeholder is the module's name in quotes.")
        }

        static var moduleStartText: LocalizedStringResource {
            .init("module.start.text", defaultValue: "Families can use it again.", table: "Admin",
                  comment: "Text of the confirmation dialog before starting a module.")
        }

        static var moduleRollback: LocalizedStringResource {
            .init("module.rollback", defaultValue: "Roll back to the previous version", table: "Admin",
                  comment: "Row and button that brings back the previously installed version of a module.")
        }

        static func moduleRollbackConfirm(_ module: String) -> LocalizedStringResource {
            .init("module.rollback.confirm", defaultValue: "Roll back \(module)?", table: "Admin",
                  comment: "Title of a confirmation dialog. The placeholder is the module's name in quotes.")
        }

        static var moduleRollbackText: LocalizedStringResource {
            .init("module.rollback.text", defaultValue: "The previously installed version comes back.", table: "Admin",
                  comment: "Text of the confirmation dialog before rolling back a module.")
        }

        static func moduleRemove(_ module: String) -> LocalizedStringResource {
            .init("module.remove", defaultValue: "Remove \(module)", table: "Admin",
                  comment: "Red row and sheet title: removes a module. The placeholder is its name.")
        }

        static var moduleRemoveFooter: LocalizedStringResource {
            .init("module.remove.footer", defaultValue: "Families lose this service and all its connections.", table: "Admin",
                  comment: "Footer under the remove row.")
        }

        static func moduleRemoveText(_ module: String) -> LocalizedStringResource {
            .init("module.remove.text", defaultValue: "The module stops, and families lose it along with their assistants' connections. You can keep the data in case you bring \(module) back.", table: "Admin",
                  comment: "Explains what removing a module does. The placeholder is its name in quotes.")
        }

        static var moduleRemoveData: LocalizedStringResource {
            .init("module.remove.data", defaultValue: "Module data", table: "Admin",
                  comment: "Header of the choice between keeping and erasing the module's data.")
        }

        static var moduleRemoveKeep: LocalizedStringResource {
            .init("module.remove.keep", defaultValue: "Keep the data", table: "Admin",
                  comment: "Choice: keep the module's data.")
        }

        static var moduleRemoveKeepText: LocalizedStringResource {
            .init("module.remove.keep.text", defaultValue: "You can install it again and carry on.", table: "Admin",
                  comment: "Explains the keep-the-data choice.")
        }

        static var moduleRemoveWipe: LocalizedStringResource {
            .init("module.remove.wipe", defaultValue: "Erase the data", table: "Admin",
                  comment: "Choice: erase the module's data.")
        }

        static var moduleRemoveWipeText: LocalizedStringResource {
            .init("module.remove.wipe.text", defaultValue: "All families' data in this module is gone for good.", table: "Admin",
                  comment: "Explains the erase-the-data choice.")
        }

        static var moduleRemoveButton: LocalizedStringResource {
            .init("module.remove.button", defaultValue: "Remove module", table: "Admin",
                  comment: "Destructive button that removes a module and keeps its data.")
        }

        static var moduleRemoveButtonWipe: LocalizedStringResource {
            .init("module.remove.button.wipe", defaultValue: "Remove and erase the data", table: "Admin",
                  comment: "Destructive button that removes a module and erases its data.")
        }

        static func moduleRemoved(_ module: String) -> LocalizedStringResource {
            .init("module.removed", defaultValue: "\(module) removed", table: "Admin",
                  comment: "Confirmation capsule after a module was removed. The placeholder is its name in quotes.")
        }

        static var moduleNotFound: LocalizedStringResource {
            .init("module.not_found", defaultValue: "There's no such module", table: "Admin",
                  comment: "Shown when a module no longer exists.")
        }

        static func stepStop(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.stop", defaultValue: "stop \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static func stepStart(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.start", defaultValue: "start \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static func stepRollback(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.rollback", defaultValue: "roll back \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static func stepRemove(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.remove", defaultValue: "remove \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static func stepVisibility(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.visibility", defaultValue: "change who can use \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static func stepSecrets(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.secrets", defaultValue: "change the secrets of \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static var secretsTitle: LocalizedStringResource {
            .init("secrets.title", defaultValue: "Secrets", table: "Admin",
                  comment: "Title of the sheet with a module's secrets.")
        }

        static func secretsText(_ module: String) -> LocalizedStringResource {
            .init("secrets.text", defaultValue: "Keys and tokens \(module) needs. The hub never shows them: an empty field keeps the current value.", table: "Admin",
                  comment: "Explains the secrets sheet. The placeholder is the module's name in quotes.")
        }

        static var secretsKeep: LocalizedStringResource {
            .init("secrets.keep", defaultValue: "leave empty to keep", table: "Admin",
                  comment: "Placeholder of a secret field that already has a value. Lowercase.")
        }

        static var secretsNone: LocalizedStringResource {
            .init("secrets.none", defaultValue: "The module declares no secrets. If it still expects one, type its name.", table: "Admin",
                  comment: "Shown when a module lists no secrets.")
        }

        static var secretsName: LocalizedStringResource {
            .init("secrets.name", defaultValue: "Name", table: "Admin",
                  comment: "Label of the field with a secret's name.")
        }

        static var secretsValue: LocalizedStringResource {
            .init("secrets.value", defaultValue: "Value", table: "Admin",
                  comment: "Label of the field with a secret's value.")
        }

        static var secretsAdd: LocalizedStringResource {
            .init("secrets.add", defaultValue: "Add another", table: "Admin",
                  comment: "Button that adds one more secret.")
        }

        static var secretsNameInvalid: LocalizedStringResource {
            .init("secrets.name.invalid", defaultValue: "A name is capital letters, digits and _, e.g. API_TOKEN.", table: "Admin",
                  comment: "Error under a secret's name. The example stays as it is.")
        }

        static var secretsSaved: LocalizedStringResource {
            .init("secrets.saved", defaultValue: "Secrets saved", table: "Admin",
                  comment: "Confirmation capsule after secrets were saved.")
        }

        static var telegramTitle: LocalizedStringResource {
            .init("telegram.title", defaultValue: "Telegram", table: "Admin",
                  comment: "Title of the Telegram settings. A brand.")
        }

        static var alertsTelegramOff: LocalizedStringResource {
            .init("alerts.telegram.off", defaultValue: "Not set up", table: "Admin",
                  comment: "Value of the Telegram row when it is not set up.")
        }

        static var alertsTelegramFooter: LocalizedStringResource {
            .init("alerts.telegram.footer", defaultValue: "One message when a module has not worked for a family for 15 minutes, and one when it works again.", table: "Admin",
                  comment: "Footer under the Telegram rows.")
        }

        static var alertsTelegramTest: LocalizedStringResource {
            .init("alerts.telegram.test", defaultValue: "Send a test message", table: "Admin",
                  comment: "Row that sends a test message to the Telegram chat.")
        }

        static var alertsTelegramTestSent: LocalizedStringResource {
            .init("alerts.telegram.test.sent", defaultValue: "Message sent", table: "Admin",
                  comment: "Confirmation capsule after the test message was sent.")
        }

        static var alertsWatched: LocalizedStringResource {
            .init("alerts.watched", defaultValue: "Watched modules", table: "Admin",
                  comment: "Section header: modules the hub checks for alerts.")
        }

        static var alertsWatchedFooter: LocalizedStringResource {
            .init("alerts.watched.footer", defaultValue: "The hub checks a module only when it is switched on here: every minute, for each family that has the module on and set up.", table: "Admin",
                  comment: "Footer under the watched modules.")
        }

        static var alertsWatchedMissing: LocalizedStringResource {
            .init("alerts.watched.missing", defaultValue: "Not installed", table: "Admin",
                  comment: "Subtitle of a watched module that is no longer installed.")
        }

        static var alertsActive: LocalizedStringResource {
            .init("alerts.active", defaultValue: "Not working now", table: "Admin",
                  comment: "Section header: the active alerts.")
        }

        static var alertsDown: LocalizedStringResource {
            .init("alerts.down", defaultValue: "The module does not answer", table: "Admin",
                  comment: "An alert's text: the module answers no family.")
        }

        static var alertsEmpty: LocalizedStringResource {
            .init("alerts.empty", defaultValue: "Everything works", table: "Admin",
                  comment: "Title shown when there are no active alerts.")
        }

        static var alertsEmptyText: LocalizedStringResource {
            .init("alerts.empty.text", defaultValue: "The hub checks the watched modules every minute and writes to Telegram when one has not worked for a family for 15 minutes.", table: "Admin",
                  comment: "Text shown when there are no active alerts.")
        }

        static var telegramText: LocalizedStringResource {
            .init("telegram.text", defaultValue: "Create a bot with @BotFather, add it to the chat and paste the bot's token and the chat's id here. The hub never shows the token: an empty field keeps it.", table: "Admin",
                  comment: "Explains the Telegram sheet. @BotFather is Telegram's bot name: keep it.")
        }

        static var telegramChat: LocalizedStringResource {
            .init("telegram.chat", defaultValue: "Chat ID", table: "Admin",
                  comment: "Label of the field with the Telegram chat's id.")
        }

        static var telegramToken: LocalizedStringResource {
            .init("telegram.token", defaultValue: "Bot token", table: "Admin",
                  comment: "Label of the field with the Telegram bot's token.")
        }

        static var telegramSaved: LocalizedStringResource {
            .init("telegram.saved", defaultValue: "Telegram settings saved", table: "Admin",
                  comment: "Confirmation capsule after the Telegram settings were saved.")
        }

        static var stepTelegram: LocalizedStringResource {
            .init("stepup.action.telegram", defaultValue: "change the Telegram settings", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static func stepWatch(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.watch", defaultValue: "start the alerts for \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static func stepUnwatch(_ module: String) -> LocalizedStringResource {
            .init("stepup.action.unwatch", defaultValue: "stop the alerts for \(module)", table: "Admin",
                  comment: "Words after \"To\" in the Face ID prompt. Lowercase.")
        }

        static var allowlistRefs: LocalizedStringResource {
            .init("allowlist.refs", defaultValue: "Branches:", table: "Admin",
                  comment: "Before the list of branches a repository may be installed from.")
        }

        static var allowlistDefaultRef: LocalizedStringResource {
            .init("allowlist.default_ref", defaultValue: "Only the default branch", table: "Admin",
                  comment: "Shown for a repository that is allowed on its default branch only.")
        }

        static var allowlistWildcard: LocalizedStringResource {
            .init("allowlist.wildcard", defaultValue: "Any repository of this owner. Safer: exact repos with their branches.", table: "Admin",
                  comment: "Warning under an allowed-repository entry that uses a wildcard.")
        }

        static var allowlistFooter: LocalizedStringResource {
            .init("allowlist.footer.refs", defaultValue: "Only the server changes this list: `docker compose exec deployer deployer allow add github.com/<owner>/<repo>@main,<branch>`. Protect every listed branch on GitHub so that only you can push to it: its history is what the hub will run.", table: "Admin",
                  comment: "Footer of the allowed-repositories screen. The text between backticks is a command: keep it, backticks included.")
        }

        static var allowlistEmpty: LocalizedStringResource {
            .init("allowlist.empty", defaultValue: "The list is empty", table: "Admin",
                  comment: "Title shown when no repository is allowed.")
        }

        static var auditToday: LocalizedStringResource {
            .init("audit.today", defaultValue: "Today", table: "Admin",
                  comment: "Header of the day section with today's log entries.")
        }

        static var auditYesterday: LocalizedStringResource {
            .init("audit.yesterday", defaultValue: "Yesterday", table: "Admin",
                  comment: "Header of the day section with yesterday's log entries.")
        }

        static var auditSystem: LocalizedStringResource {
            .init("audit.system", defaultValue: "System", table: "Admin",
                  comment: "Who did it: the hub itself, not a person.")
        }

        static var auditMore: LocalizedStringResource {
            .init("audit.more", defaultValue: "Show more", table: "Admin",
                  comment: "Button that loads older log entries.")
        }

        static var auditEmptyTitle: LocalizedStringResource {
            .init("audit.empty.title", defaultValue: "Nothing here yet", table: "Admin",
                  comment: "Title shown when the log is empty.")
        }

        static var auditEmptyAdmin: LocalizedStringResource {
            .init("audit.empty.admin", defaultValue: "Module installs and other admin actions will show up here.", table: "Admin",
                  comment: "Text shown when the hub log is empty.")
        }

        static var auditWho: LocalizedStringResource {
            .init("audit.who", defaultValue: "Who", table: "Admin",
                  comment: "Row in a log entry: who did it.")
        }

        static var auditWhen: LocalizedStringResource {
            .init("audit.when", defaultValue: "When", table: "Admin",
                  comment: "Row in a log entry: when.")
        }

        static var auditTarget: LocalizedStringResource {
            .init("audit.target", defaultValue: "Target", table: "Admin",
                  comment: "Row in a log entry: what it was done to.")
        }

        static var auditIP: LocalizedStringResource {
            .init("audit.ip", defaultValue: "IP address", table: "Admin",
                  comment: "Row in a log entry: the network address it came from.")
        }

        static var auditAction: LocalizedStringResource {
            .init("audit.action", defaultValue: "Event", table: "Admin",
                  comment: "Row in a log entry: the technical event name.")
        }

        static var auditDetail: LocalizedStringResource {
            .init("audit.detail", defaultValue: "Details", table: "Admin",
                  comment: "Section header in a log entry: extra details.")
        }

        /// The words of an audit action (`audit.action.<action>`); nil for an action the app does not know.
        static func auditWords(_ action: String) -> LocalizedStringResource? {
            switch action {
            case "account.create":
                .init("audit.action.account.create", defaultValue: "Family created", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Family created\"). Short.")
            case "account.delete":
                .init("audit.action.account.delete", defaultValue: "Family deleted", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Family deleted\"). Short.")
            case "account.invite.create":
                .init("audit.action.account.invite.create", defaultValue: "Invite created", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Invite created\"). Short.")
            case "account.invite.revoke":
                .init("audit.action.account.invite.revoke", defaultValue: "Invite revoked", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Invite revoked\"). Short.")
            case "account.legacy-key.revoke":
                .init("audit.action.account.legacy-key.revoke", defaultValue: "Site key revoked", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Site key revoked\"). Short.")
            case "account.member.remove":
                .init("audit.action.account.member.remove", defaultValue: "Person removed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Person removed\"). Short.")
            case "account.recovery.create":
                .init("audit.action.account.recovery.create", defaultValue: "Recovery link created", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Recovery link created\"). Short.")
            case "account.recovery.revoke":
                .init("audit.action.account.recovery.revoke", defaultValue: "Recovery link revoked", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Recovery link revoked\"). Short.")
            case "admin.issue-link":
                .init("audit.action.admin.issue-link", defaultValue: "Device link issued on the server", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Device link issued on the server\"). Short.")
            case "admin.legacy-key.import":
                .init("audit.action.admin.legacy-key.import", defaultValue: "Site key added", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Site key added\"). Short.")
            case "admin.legacy-key.revoke":
                .init("audit.action.admin.legacy-key.revoke", defaultValue: "Site key revoked", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Site key revoked\"). Short.")
            case "admin.reset-access":
                .init("audit.action.admin.reset-access", defaultValue: "Admin access reset", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Admin access reset\"). Short.")
            case "admin.setup-link":
                .init("audit.action.admin.setup-link", defaultValue: "Setup link created", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Setup link created\"). Short.")
            case "alerts.telegram":
                .init("audit.action.alerts.telegram", defaultValue: "Telegram settings changed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Telegram settings changed\"). Short.")
            case "alerts.watched":
                .init("audit.action.alerts.watched", defaultValue: "Watched modules changed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Watched modules changed\"). Short.")
            case "auth.device":
                .init("audit.action.auth.device", defaultValue: "Device connected", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Device connected\"). Short.")
            case "auth.device-link.create":
                .init("audit.action.auth.device-link.create", defaultValue: "Device link created", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Device link created\"). Short.")
            case "auth.device-link.revoke":
                .init("audit.action.auth.device-link.revoke", defaultValue: "Device link revoked", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Device link revoked\"). Short.")
            case "auth.join":
                .init("audit.action.auth.join", defaultValue: "Joined by invite", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Joined by invite\"). Short.")
            case "auth.login":
                .init("audit.action.auth.login", defaultValue: "Signed in", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Signed in\"). Short.")
            case "auth.login.fail":
                .init("audit.action.auth.login.fail", defaultValue: "Failed sign-in", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Failed sign-in\"). Short.")
            case "auth.logout":
                .init("audit.action.auth.logout", defaultValue: "Signed out", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Signed out\"). Short.")
            case "auth.passkey.add":
                .init("audit.action.auth.passkey.add", defaultValue: "Passkey added", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Passkey added\"). Short.")
            case "auth.passkey.delete":
                .init("audit.action.auth.passkey.delete", defaultValue: "Passkey removed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Passkey removed\"). Short.")
            case "auth.recover":
                .init("audit.action.auth.recover", defaultValue: "Access restored", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Access restored\"). Short.")
            case "auth.register":
                .init("audit.action.auth.register", defaultValue: "Registered", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Registered\"). Short.")
            case "auth.session.revoke":
                .init("audit.action.auth.session.revoke", defaultValue: "Signed out on a device", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Signed out on a device\"). Short.")
            case "auth.sessions.revoke":
                .init("audit.action.auth.sessions.revoke", defaultValue: "Other devices signed out", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Other devices signed out\"). Short.")
            case "auth.stepup":
                .init("audit.action.auth.stepup", defaultValue: "Identity confirmed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Identity confirmed\"). Short.")
            case "module.consent.reset":
                .init("audit.action.module.consent.reset", defaultValue: "Connections reset after an update", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Connections reset after an update\"). Short.")
            case "module.deploy":
                .init("audit.action.module.deploy", defaultValue: "Module deployed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module deployed\"). Short.")
            case "module.disable":
                .init("audit.action.module.disable", defaultValue: "Service switched off", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Service switched off\"). Short.")
            case "module.enable":
                .init("audit.action.module.enable", defaultValue: "Service switched on", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Service switched on\"). Short.")
            case "module.remove":
                .init("audit.action.module.remove", defaultValue: "Module removed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module removed\"). Short.")
            case "module.remove.done":
                .init("audit.action.module.remove.done", defaultValue: "Module data erased", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module data erased\"). Short.")
            case "module.remove.fail":
                .init("audit.action.module.remove.fail", defaultValue: "Module removal failed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module removal failed\"). Short.")
            case "module.rollback":
                .init("audit.action.module.rollback", defaultValue: "Module rolled back", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module rolled back\"). Short.")
            case "module.secrets":
                .init("audit.action.module.secrets", defaultValue: "Module secrets changed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module secrets changed\"). Short.")
            case "module.setup":
                .init("audit.action.module.setup", defaultValue: "Service setup changed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Service setup changed\"). Short.")
            case "module.start":
                .init("audit.action.module.start", defaultValue: "Module started", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module started\"). Short.")
            case "module.stop":
                .init("audit.action.module.stop", defaultValue: "Module stopped", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module stopped\"). Short.")
            case "module.visibility":
                .init("audit.action.module.visibility", defaultValue: "Module access changed", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Module access changed\"). Short.")
            case "oauth.client.register":
                .init("audit.action.oauth.client.register", defaultValue: "Assistant registered", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Assistant registered\"). Short.")
            case "oauth.grant.create":
                .init("audit.action.oauth.grant.create", defaultValue: "Assistant connected", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Assistant connected\"). Short.")
            case "oauth.grant.revoke":
                .init("audit.action.oauth.grant.revoke", defaultValue: "Assistant disconnected", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Assistant disconnected\"). Short.")
            case "oauth.refresh.reuse":
                .init("audit.action.oauth.refresh.reuse", defaultValue: "Old token reused — connection revoked", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Old token reused — connection revoked\"). Short.")
            case "person.erase":
                .init("audit.action.person.erase", defaultValue: "Person's data erased from the services", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Person's data erased from the services\"). Short.")
            case "person.erase.fail":
                .init("audit.action.person.erase.fail", defaultValue: "Erasing a person's data failed; retrying", table: "Admin",
                      comment: "The name of an event in the hub's log (\"Erasing a person's data failed; retrying\"). Short.")
            default: nil
            }
        }
    }
}
