// Command peribolos-config renders the peribolos organisation config from the
// team files in org-reconcile/teams.
//
// A file is named after its team slug, which is the team: there is no name key,
// so editing a file cannot rename a team. Only the keys description, privacy,
// maintainers and members are accepted, and each member is a login, bare or as
// `github: <login>`. Unknown keys, repeated keys, more than one document and
// anything that is not a login are errors rather than silently ignored input.
//
// Org membership comes from the teams alone: members is the union of every team
// except the admins team, admins is the union of the admins team. Anyone in no
// team is removed by peribolos.
package main
