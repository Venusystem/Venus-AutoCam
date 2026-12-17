# Hikvision ISAPI test fixtures

**These XML documents are synthetic. None was captured from a real Hikvision
device.** They were written by hand from the element names and value lists in
Hikvision's published ISAPI documentation (RaCM service specification:
`InputProxyChannelStatus`, `hdd`, `CMSearchDescription`/`CMSearchResult`,
`ResponseStatus`) and commonly documented `DeviceInfo` fields.

Known gaps between these fixtures and real firmware (to be closed during
hardware UAT, see docs/COMPATIBILITY.md):

- Namespaces vary by firmware (`hikvision.com/ver20`, `isapi.org/ver20`,
  `std-cgi.com/ver20`); fixtures use a mix to exercise namespace-agnostic parsing.
- Search results: the specification example uses `<matchElement>` while many
  integrations report `<searchMatchItem>`; both are fixtured.
- Search time zone semantics (UTC vs device-local time printed with `Z`) are
  unverified.
- Serial numbers, MAC addresses and IPs below are made-up documentation values.
