# User Guide

This guide helps operators and clinicians run daily workflows in Osgiliath.

## 1. Sign In

1. Open your Osgiliath HTTPS URL in a modern browser.
2. Enter your email and password, or select **Sign in with Passkey**.
3. Verify your active tenant mode (`standard` or `clinical`) in the top bar.

## 2. Manage Cases and Encounters

1. Open **Cases** from the left navigation rail.
2. Click **New Case** to open an intake form.
3. Set priority, skill tag, and language.
4. Track SLA countdown timers directly on each case card.
5. Update case status or assign another actor as work progresses.

## 3. Book Appointments

1. Open **Calendar** from the navigation rail.
2. Select a clinician or resource to check free slots.
3. Click an open slot and enter the subject reference.
4. Click **Confirm Booking**.
5. Osgiliath locks the slot to prevent double-booking across synced calendars.

## 4. Use the AI Co-Pilot and HITL Queue

1. Open the **Co-Pilot** drawer inside any case.
2. Ask a question or request a draft reply.
3. Review the grounded response and its RAG source citations.
4. Open **Approvals (HITL)** to approve or reject pending autonomous bot actions.

## 5. Handle Calls and Emergency Access

1. Set your agent status to **Available** in the telephony bar.
2. Answer incoming WebRTC calls with one click.
3. If your network drops, click **Rejoin Call** to trigger Auto-Catch recovery.
4. For urgent restricted patient records, click **Break-Glass Access** and enter a justification.

## 6. Run QA and DSAR Erasure

1. Supervisors open **QA Scoring** to score completed calls against a rubric.
2. Compliance officers open **Privacy / DSAR** to trigger crypto-shredding for a subject reference.
