# Clinical FHIR R4

Osgiliath supports clinical workflows when a tenant runs in `clinical` mode.

## FHIR R4 Profiles

Osgiliath maps internal records to HL7 FHIR R4 resources defined in `contracts/fhir/r4_profiles.json`.

- **Patient**: Maps subject demographics and `mrn_blind_idx` with encrypted payload storage.
- **Encounter**: Maps clinical cases, triage priority, care pathway stage, and assigned clinician.
- **Appointment**: Syncs clinical slots across internal calendars, Outlook, Google, and CalDAV.

## Minimum Necessary RBAC

Role-Based Access Control enforces the HIPAA Minimum Necessary standard.

- **Front Desk**: Views appointment slots and basic contact fields only.
- **Clinician**: Views assigned encounters, clinical notes, and care pathway tasks.
- **Billing**: Views coding and encounter metadata without clinical narrative notes.
- **Auditor**: Views hash-chained `audit_ledger` entries without decrypting patient payloads.

## Break-Glass Emergency Access

Clinicians can override normal encounter restrictions during life-safety emergencies.

1. Click **Break-Glass Access** on the restricted patient record.
2. Enter a clinical justification code and reason.
3. Osgiliath grants time-boxed read access for the emergency window.
4. Osgiliath writes a high-priority entry to `audit_ledger` and alerts the compliance officer.

## Safe Harbor De-Identification

Osgiliath removes all 18 HIPAA Safe Harbor identifiers before exporting analytics or training datasets.

- Scrubbers strip names, exact dates, phone numbers, MRNs, emails, and street addresses.
- Generalized age bands and three-digit ZIP prefixes remain when population counts allow.
