# peribolos-config

This is a temporary solution to build a peribolos config from per-team
yaml files instead of having one massive hand-maintained file.

This should be removed once we can manage memebership via CAM again.

GHAS membership comes from the current org team
`ghas-admin-security-validation-and-testing-1`, not its local YAML file.
Suspended GHAS accounts are excluded from both team and org membership.
The local GHAS `.yml` and `.yaml` files are ignored.

Set `GH_TOKEN` (or `GITHUB_TOKEN`) to a token that can read org team members
and user suspension status. Classic personal access tokens need `read:org`;
fine-grained and GitHub App tokens need organization Members read permission.

```sh
cd hack/peribolos-config
go run . --teams ../../org-reconcile/teams --org openmcp \
  --output peribolos.yaml
```

`--org` selects the organization. `--github-endpoint` defaults to
`https://github.tools.sap/api/v3`, using `GHE_HOST` when set.
API errors, missing suspension status, and empty active GHAS membership
abort generation without writing output.

Callers, including the container runner, must pass the token to this command.
