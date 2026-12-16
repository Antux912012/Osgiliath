# Compliance Matrix

Osgiliath enforces regional privacy controls based on the tenant `compliance_region` setting.

## Regional Controls

| Region | Frameworks | Key Osgiliath Controls |
| :--- | :--- | :--- |
| **EU** | GDPR, EU AI Act | PII scrubbing, DSAR crypto-shredding, HITL approval, local AI option |
| **US** | HIPAA, CCPA | Minimum Necessary RBAC, Break-Glass audit, Safe Harbor export, BAA logs |
| **CA** | PIPEDA, PHIPA | Consent tracking, Canadian data residency, audit ledger |
| **ME** | PDPL (UAE, KSA) | Regional data residency, local AI lock, strict access logs |
| **JP** | APPI | Purpose-bound access, anonymized analytics, transfer audit |
| **AU** | Privacy Act, My Health | APP-aligned RBAC, 000 emergency routing, breach audit trail |
| **NZ** | Privacy Act, HIPC | Health information RBAC, 111 emergency routing, DSAR erasure |

## Tamper-Evident Audit Ledger

Every state change writes a row to `audit_ledger`.

- Each entry stores `prev_hash` and `entry_hash` in a cryptographic hash chain.
- Auditors verify ledger integrity without decrypting sensitive case payloads.

## DSAR Crypto-Shredding

Osgiliath fulfills Right-to-Erasure requests without rewriting immutable audit logs.

1. Operator triggers a DSAR erasure request for a `subject_ref`.
2. Osgiliath deletes `wrapped_dek` and sets `shredded_at` in `subject_keys`.
3. All `encrypted_payload` rows for that subject become permanently unreadable.
4. `audit_ledger` retains the hash-chained compliance proof with zero personal data.
