package i18n

func init() {
	add(localconfMsgs)
}

var localconfMsgs = map[string]msg{
	"localconf.env_file":     {"env.file: %q must be a file name, without a directory", "env.file : %q doit être un nom de fichier, sans répertoire"},
	"localconf.env_name":     {"env.vars: name %q is invalid or duplicated", "env.vars : nom %q invalide ou dupliqué"},
	"localconf.env_from":     {"env.vars.%s.from: %q is invalid or still declared in env.vars", "env.vars.%s.from : %q invalide ou encore déclaré dans env.vars"},
	"localconf.env_obsolete": {"env.obsolete: %q is invalid or still declared in env.vars", "env.obsolete : %q invalide ou encore déclaré dans env.vars"},
	"localconf.section":      {"%s: a table is expected", "%s : table attendue"},
	"localconf.not_mapping":  {"a table is expected at the root", "table attendue à la racine"},
	"localconf.move_path":    {"moves: invalid path %q (key.key[name].key)", "moves : chemin %q invalide (clé.clé[nom].clé)"},
	"localconf.move_file":    {"moves.file: %q is invalid (config.yaml, clients/<name>.yaml or clients/*.yaml)", "moves.file : %q invalide (config.yaml, clients/<nom>.yaml ou clients/*.yaml)"},
	"localconf.move_star":    {"moves: %q → %q: [*] only selects the parent of a renamed or removed key", "moves : %q → %q : [*] ne désigne que le parent d'une clé renommée ou supprimée"},
	"localconf.move_self":    {"moves: %q → %q: the target is the source or is inside it", "moves : %q → %q : la cible est la source ou se trouve dedans"},
	"localconf.used_by":      {"used by: %s", "utilisée par : %s"},
	"localconf.env_header":   {"Personal environment variables, not shared: uncomment and fill in the ones you use", "Variables d'environnement personnelles, non partagées : décommenter et renseigner celles qui servent"},
	"localconf.file_header":  {"Personal overlay, not shared: uncomment and fill in the sections you use", "Surcharge personnelle, non partagée : décommenter et renseigner les sections qui servent"},

	"cli.init.short":        {"Prepares or updates the personal files (environment variables, local/ overlay)", "Prépare ou met à jour les fichiers personnels (variables d'environnement, surcharge local/)"},
	"cli.init.long":         {"Creates the missing personal files from the shared configuration and local.model.yaml, with entries that have no value commented out, converts the existing ones to the current format (values kept, previous version saved) and adds new entries as comments. Also done by infrai sync and at startup when local.model.yaml exists.", "Crée les fichiers personnels absents d'après la configuration partagée et local.model.yaml, entrées sans valeur en commentaire, convertit ceux qui existent au format courant (valeurs conservées, version précédente sauvegardée) et ajoute les nouvelles entrées en commentaire. Fait aussi par infrai sync et au démarrage quand local.model.yaml existe."},
	"cli.flag.init_dry_run": {"show the changes without writing anything", "affiche les changements sans rien écrire"},
	"cli.init.dry":          {"(not written) ", "(non écrit) "},
	"cli.init.created":      {"%s: created, entries without a value are commented out", "%s : créé, entrées sans valeur en commentaire"},
	"cli.init.migrated":     {"%s: converted to the current format (%s)", "%s : converti au format courant (%s)"},
	"cli.init.backup":       {", previous version: %s", ", version précédente : %s"},
	"cli.init.added":        {"%s: added as comments, to fill in if needed: %s", "%s : ajouté en commentaire, à renseigner au besoin : %s"},
	"cli.init.current":      {"personal files up to date", "fichiers personnels à jour"},
	"cli.init.unset":        {"variables without a value: %s", "variables sans valeur : %s"},
	"cli.init.source":       {"to load from the shell startup file: [ -r \"%[1]s\" ] && . \"%[1]s\"", "à charger dans le fichier de démarrage du shell : [ -r \"%[1]s\" ] && . \"%[1]s\""},
	"cli.err.local_update":  {"personal files not updated: %v", "fichiers personnels non mis à jour : %v"},
	"cli.err.local_undone":  {"update of the personal files undone, the configuration no longer loads with it: %v", "mise à jour des fichiers personnels annulée, la configuration ne se charge plus avec elle : %v"},
	"cli.err.local_restore": {"the configuration no longer loads after the update of the personal files (%v) and they could not all be restored: %v", "la configuration ne se charge plus après la mise à jour des fichiers personnels (%v) et ils n'ont pas tous pu être restaurés : %v"},
}
