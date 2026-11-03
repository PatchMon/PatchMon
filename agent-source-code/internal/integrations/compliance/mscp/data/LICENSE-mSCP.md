# macOS Security Compliance Project content

The `macos-*.json.gz` files in this directory are adapted from the
**macOS Security Compliance Project (mSCP)** by the National Institute of
Standards and Technology (NIST) and contributors:
https://github.com/usnistgov/macos_security

Source releases:

| File | mSCP release |
|------|--------------|
| `macos-13.json.gz` | `ventura_rev6` |
| `macos-14.json.gz` | `sonoma_rev5` |
| `macos-15.json.gz` | `sequoia_rev4` |
| `macos-26.json.gz` | `tahoe_rev3` |
| `macos-27.json.gz` | `release_27.0` |

Licence: Creative Commons Attribution 4.0 International (CC BY 4.0),
https://creativecommons.org/licenses/by/4.0/. Contributions from the United
States Government are not subject to copyright protection in the United States.

Modified: converted from YAML to JSON, reduced to the rule fields the PatchMon
agent needs (id, title, check, expected result, severity, tags, CIS, NIST
800-53r5 and DISA STIG references, fix text, baseline membership), with
organisation-defined values resolved per baseline. The `discussion` field has
been removed, so no Apple Inc. Vendor Description content is included.

The CIS Benchmarks are referenced with the permission and support of the
Center for Internet Security (CIS). PatchMon's CIS profiles are derived from the
mSCP mapping and are not a CIS-certified product.
