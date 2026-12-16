# Owner-internal Android test scope

Updated2026-11-17. This narrows current preparation. It is not a worldwide export clearance, a completed Play certification, or permission to publish beyond the selected account.

## Current distribution facts

- The owner selected Free to download and one owner-controlled Play Store account for this development test. The address is kept private. No additional testers or public launch are authorized by that choice.
- Mnet is a new product under active development. The current engineering task is to test that owner's Android device before a possible future Multies integration. The integration is not implemented or a present recipient relationship. **Update 16 December 2026:** that integration now exists in source (Android version 17 joins through Multies; see [status](STATUS.md)). It has not been released, and as the next section says, a Multies rollout is not covered by the narrow route assessed here.
- The owner confirmed Fintex Australia Pty Ltd as Mnet's legal operator, contact@fintex.au as its support/deletion route, and monitoring of that inbox on2026-11-17. The owner separately confirmed on2026-11-17 that Fintex is headquartered in Australia, this test is for its own internal product development, and the owner/Fintex act privately rather than for or controlled by a government.
- The binary uses WireGuard and published Go cryptographic dependencies. Public source availability and standard cryptography are relevant facts, not a substitute for the conditions of a particular export authorization.

## Narrow export route to assess

15CFR740.17(a)(1)(i) authorizes qualifying exports/reexports/transfers for internal development or production of new products by private-sector end users headquartered in a Supplement3 country, without classification requests or the specified classification/sales reports. Its note includes individuals not acting for a foreign government and private commercial firms. Official Supplement3 lists Australia.

The resolved one-owner test makes this route a better fit to assess than a general public or third-party beta. Preserve its internal-development restriction. Do not silently treat an eventual production release, unrelated tester, corporate deployment or Multies rollout as covered. Section740.17 has scope and other restrictions beyond its short summary; the applicable regulations and actual parties/end use control the decision.

Keep final distribution limited to that owner and internal-development purpose, check relevant restrictions and retain the final binary/source/dependency inventory. The owner-confirmed facts support assessing this bounded transaction under740.17(a)(1)(i), not a general worldwide beta. The console's certification covers compliance and authorization for export, not merely awareness that encryption exists. No exporter filing, importer undertaking or whole-product classification has been made here.

## Wider release through Multies

Added 2026-12-17. Version 17 is meant for people in several Multies workspaces, so the internal-development route above does not cover it. The route to use instead, from our own reading of the regulation text, is self-classification under 15 CFR 740.17(b)(1) or as a mass market product. This is not legal advice, and no lawyer or agency has reviewed it.

- Do not distribute to embargoed countries. Leave them out of the Play country list.
- Send the yearly self-classification report by 1 February, covering the year before, to crypt-supp8@bis.doc.gov and enc@nsa.gov. The first is due 1 February 2027. It has not been sent.

## Hosting facts verified for privacy preparation

A current read of the configured service confirms Render free compute, Singapore region, one Docker instance and no persistent disk. The deployed command stores control state under a temporary local path. Its service environment currently exposes only the admin-password variable; no identity-provider settings appear there. The deployed source revision remains separate from the latest Android source. Do not infer that every source feature is enabled live.

Render documents loss of local filesystem changes on redeploy, restart or idle spin-down. That is an availability/data-loss limit, not a complete deletion process. Provider runtime logs have their own retention based on the workspace plan; a free compute instance does not establish the workspace plan or a precise provider-log retention duration. Neither provider-side backups/log streams nor support-mailbox handling have been fully verified. No service, plan, deployment, credential or logging setting was changed for this check.

The [published internal-test privacy policy](https://maisysen.github.io/Mnet/) describes these boundaries and manual requests without claiming a precise provider-log duration or automatic all-data deletion. The older review draft is historical. Broader provider inventory and deletion tooling remain work, not an invented fixed-period requirement before any internal upload.

## Sources

- https://www.ecfr.gov/current/title-15/subtitle-B/chapter-VII/subchapter-C/part-740/section-740.17
- https://media.bis.gov/learn-support/encryption-controls/license-exception-enc-740.17-a
- https://www.bis.gov/regulations/ear/part-740/supplement-3-740/license-exception-enc-favorable-treatment-countries
- https://render.com/docs/free
- https://render.com/docs/logging

Account/service identifiers, test addresses, credentials and private provider responses are deliberately excluded from this public source record.
