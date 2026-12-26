# Windows Server baseline content

The `windows-*.json` files in `agent-source-code/internal/integrations/compliance/winbaseline/data/` of the PatchMon
source code are adapted from two Microsoft sources:

| Source | Commit | Licence | Used for |
|---|---|---|---|
| Azure Policy guest configuration baselines, https://github.com/MicrosoftDocs/azure-docs (`articles/governance/policy/samples/`), © Microsoft Corporation | `e6a3fd8d63a93d184c22fbceedb6e2c349f29c33` (Windows Server 2025), `c0102f05128130f985149295393b809084c0b50d` (2016, 2019 and 2022) | Creative Commons Attribution 4.0 International, https://creativecommons.org/licenses/by/4.0/ | Settings, titles, expected values and severity |
| OSConfig baseline manifests, https://github.com/microsoft/osconfig (`manifests/`), © Microsoft Corporation | `d0fbae55899278d352acc25dcd1ef05be6074127` | MIT, text below | Which settings apply to each server version and role |

Microsoft provides the azure-docs content as is, without warranties (section 5 of the CC BY 4.0 licence).

Changes made: converted to JSON, reduced to title, setting, place, expected value and severity, severities mapped to
high, medium and low, rules that several versions share given the id and title of the older versions and the severity
of Windows Server 2025, seven registry places in the Server 2025 table corrected, default administrator names in other
languages added, the account lockout rule split into three, and Microsoft's descriptions left out.

Microsoft does not endorse PatchMon or this adaptation. Microsoft, Azure and Windows Server are trademarks of the
Microsoft group of companies.

## MIT License (microsoft/osconfig)

Copyright (c) Microsoft Corporation.

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated
documentation files (the "Software"), to deal in the Software without restriction, including without limitation the
rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit
persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the
Software.

THE SOFTWARE IS PROVIDED *AS IS*, WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE
WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
