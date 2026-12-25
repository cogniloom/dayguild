"""Hosted-service notices only. Self-hosters must supply their own notices."""
CONTACT = """<a href="mailto:hello@teraniq.com">hello@teraniq.com</a>"""
OPERATOR = """<a href="https://ariregister.rik.ee/eng/company/17394227/teraniq-O%C3%9C">teraniq OÜ</a>, registry code 17394227, Ahtri tn 12, 15551 Tallinn, Estonia"""
DATE = "25 December 2026"
PRIVACY = f"""
<p class="notice-date">Effective {DATE}</p>
<h2>Who handles your data</h2>
<p>This policy covers dayguild.com, Dayguild Accounts, the hosted app and Dayguild Connect when used with this service. The operator is {OPERATOR}. Contact {CONTACT} about your account or privacy. A self-hosted installation has its own operator.</p>
<p>We act as controller for account administration, service operations and security. If an organization directs how personal data in its Guild is used, it may be the controller for that content and we process it on its instructions. Contact the Guild owner about their use of your data. If your organization needs a processing agreement, contact us before uploading personal data.</p>
<h2>What we receive and why</h2>
<ul>
<li><strong>Accounts and membership.</strong> We use your email, username, verification state, account ID, sign-in records, password verifier and any authenticator or passkey registration to provide access. Passkey private keys and biometric checks stay with your authenticator. A Guild owner can supply your address to invite you. Members can see membership details including names, roles and email addresses.</li>
<li><strong>Project work.</strong> We store your setup answers, tasks, uploads submitted to the service, comments, assignment history, agent profiles, prompts, results, approvals, notifications and audit entries to provide project management and support. Other people can include information about you in their work. Access depends on membership and permissions.</li>
<li><strong>Migration files.</strong> Your browser parses the original file locally. Preview reads visible project records to identify duplicates. When you confirm, mapped task fields go to Dayguild. Exports are downloaded to your device and may include other people’s information.</li>
<li><strong>Connections and delivery.</strong> Pairing records, access grants, device identifiers, notification endpoints, usage information and any hosted API key enable the features you choose. Do not include secrets or sensitive personal information in task text or imported files.</li>
<li><strong>Feature requests.</strong> When you publish an idea for Dayguild or Rembero, all signed-in Dayguild members across Guilds can read the title and description and see the vote count. We use account IDs to enforce one vote per person and let you withdraw your suggestion or remove a vote. Your name, email and individual votes are hidden from other members. Withdrawn ideas and their votes are removed from the board.</li>
<li><strong>Product diagnostics.</strong> We use operation names, account and project identifiers, timing, outcome and service resource measurements to troubleshoot failures and improve the product. The separate activity log keeps up to 100,000 events for up to 24 hours. It excludes prompts, task descriptions, notes, request bodies and credentials. Authorized teraniq operators use an audited, read-only console with two-factor authentication to inspect these events, account and project details, task statuses and usage totals across Guilds.</li>
<li><strong>Security and reliability.</strong> Requests can include IP address, browser and device information, timestamps, request paths, errors and usage counters. We use them to deliver pages, limit abuse, investigate incidents and maintain reliability.</li></ul>
<h2>Legal bases</h2>
<p>We process data necessary to provide the service you request under our contract with you. We rely on legitimate interests for invitations, support, service reliability, preventing misuse and defending claims, balanced against individual rights. We process information to meet applicable legal obligations. Where processing relies on consent, including optional device permissions where applicable, you can withdraw it at any time without affecting earlier lawful processing.</p>
<h2>AI and optional memory</h2>
<p>Codex runs can send task text, project context, agent instructions, conversations, selected memory and related metadata to your runner and OpenAI. Your subscription session stays on the paired computer. With hosted API access the service uses the supplied key to call the provider. Enabling background work can send new assignments automatically. Review <a href="https://openai.com/policies/privacy-policy/">OpenAI’s policy</a> and your plan settings before using it.</p>
<p>After you authorize Rembero, Dayguild provides the account identifier, username and verified email needed for linking. A separate choice brings a note’s project, topic, revision and text into Dayguild for preview. Confirming shares a snapshot for future work with your agents. Stop sharing in Your guild. Changes at the source do not update copies already shared. See <a href="https://rembero.com/privacy">Rembero’s policy</a>.</p>
<p>Agents can suggest decisions or update work according to your settings. We do not use these features to make solely automated decisions about you with legal or similarly significant effects. Do not rely on agent output for such decisions.</p>
<h2>Recipients and international processing</h2>
<p>Hosting infrastructure in the EU processes service data. Cloudflare handles web delivery and anti-abuse checks, including Turnstile. Resend handles recipient addresses and email content. If enabled, browser push providers, Apple or Google may process device tokens and generic alerts. Connected clients, runners and integrations receive the data their authorized operations require. Authorized personnel may access data to operate the service, resolve support requests or investigate abuse. We may disclose data where legally required.</p>
<p>These providers and devices may process data outside the European Economic Area. EU hosting does not mean all processing stays in the EU. For transfers subject to GDPR restrictions, an applicable adequacy decision or appropriate safeguards such as the European Commission’s standard contractual clauses are required unless a specific lawful exception applies. Contact us for the destinations, safeguards and a copy of those relevant to your data.</p>
<h2>Storage and retention</h2>
<p>Connections use HTTPS. Hosted account and Guild databases use encryption at rest. The service must be able to read data to process it. There is no end-to-end encryption of board content. Protect your devices, local runner files and downloaded exports separately.</p>
<p>We keep account and workspace records while needed to provide the account or maintain shared Guild work. Archiving hides an item without erasing its history. Removing a member does not remove shared project records. Invitation links expire after 48 hours and expired entries are cleared during subsequent invitation activity. Expiring sign-in records, device sessions and temporary grants are retained according to their purpose and expiry. Security and support records are retained as needed to resolve incidents, comply with law and handle claims. Residual backup copies, if any, expire through the backup rotation. Contact us for deletion.</p>
<h2>Cookies and device storage</h2>
<p>Session and authorization cookies keep you signed in and verify authentication flows. Security providers may use identifiers to prevent abuse. The app stores interface preferences locally, caches an offline page and can register for push. Clearing site data may sign you out and reset preferences. Disable push in Notifications or device settings.</p>
<h2>Your choices and rights</h2>
<p>You can export project views, change notification preferences, unpair devices and stop sharing memory. For access, correction, erasure, restriction, portability or objections, including objections to legitimate-interest processing, email {CONTACT}. We may verify your identity. Use the minimum details needed and never send a password or key. We respond within the applicable time limits, ordinarily one month. Rights may be limited by law and the rights of others.</p>
<p>You can lodge a complaint with your local supervisory authority or the <a href="https://www.aki.ee/en">Estonian Data Protection Inspectorate</a>. See the <a href="https://www.edpb.europa.eu/sme-data-protection-guide/respect-individuals-rights_en">European Data Protection Board guide</a> for more information. We will update this notice when processing changes and highlight material changes.</p>
"""
TERMS = f"""
<p class="notice-date">Effective {DATE}</p>
<h2>The service</h2>
<p>These terms cover the hosted Dayguild public beta operated by {OPERATOR}. You can reach us at {CONTACT} or by post. By signing up you agree to these terms. Use the service only if you can enter this agreement. If you represent an organization, you must have authority to act on its behalf.</p>
<p>Dayguild provides project boards, team collaboration and optional connections to Codex and Rembero. You need internet access and a supported browser. Subscription-based agent work requires Dayguild Connect running on a compatible computer you control. See <a href="/downloads/">supported systems</a> and <a href="/docs/">documentation</a>.</p>
<h2>Beta access and cost</h2>
<p>Dayguild is free during this public beta. You can create one Guild with one portfolio, up to five projects and three invited people. Fair-use, storage, request and runtime limits apply to keep the service available. We may offer additional plans later. You will not be automatically enrolled in a paid plan. Separate provider subscriptions and API usage may cost money.</p>
<h2>Your account and team</h2>
<p>Provide accurate account information, secure your devices and sign-in methods, and report suspected unauthorized access promptly. Invite only authorized people. Guild owners manage membership. Review permissions and exports before sharing information. Removing someone cannot recall prior downloads.</p>
<h2>Your work and our permission to process it</h2>
<p>You retain your rights in your content. You give us the limited permission needed to store, process, transmit and display that content to operate the service, including through providers and integrations you enable. You must have the rights and legal basis to upload, import, process and share that information. Keep independent copies of important work. Do not upload regulated or highly sensitive personal data to this beta.</p>
<p>Use dedicated credential fields for supported keys. Do not put credentials in task text or exported files. See the <a href="/privacy/">privacy policy</a> for data handling and rights.</p>
<h2>Agents, integrations and costs</h2>
<p>Use only provider accounts and runners you are authorized to use. Third-party terms and usage limits apply. An assignment can initiate processing and incur charges if you enable background work. Check model, task and approval settings before you delegate. AI outputs may be inaccurate or incomplete. Review them before taking action. You are responsible for the instructions and access you give your agents.</p>
<p>Imports create unassigned tasks. Review the field mapping and permissions before confirming. Exports are portable task data. They cannot reconstruct every feature or restore a whole workspace.</p>
<h2>Acceptable use</h2>
<p>Do not use the service unlawfully, infringe others’ rights, send unsolicited bulk messages, introduce malicious content, mislead users or attempt unauthorized access. Do not bypass quotas, probe other Guilds, overload our API or runners, or use automated agents to circumvent controls. Report security concerns using our <a href="https://github.com/cogniloom/dayguild/security/policy">security policy</a>.</p>
<h2>Availability and changes</h2>
<p>The beta can change or be interrupted. We do not guarantee uninterrupted operation, data recovery or a particular AI result. We may limit or suspend access to address misuse, legal obligations or risks to the service. Where practicable, we will explain the reason and allow you to resolve the issue. We will give reasonable notice of material changes or discontinuation where possible and follow any mandatory notice and consent requirements.</p>
<h2>Ending use and support</h2>
<p>You can stop using Dayguild at any time. Export needed records, unpair devices and email {CONTACT} to request closure or exercise applicable withdrawal rights. Include your account address and what you want to do. Do not include credentials. Where a statutory withdrawal period applies, you can withdraw by a clear statement within that period, generally 14 days from conclusion of the service contract. Shared work may remain available to other authorized members as explained in the privacy policy.</p>
<p>For a complaint, contact us first. Consumers may also contact the <a href="https://ttja.ee/en/consumer-disputes-committee">Estonian Consumer Disputes Committee</a> where eligible, or use the remedies available in their country. No provision limits non-waivable consumer protections, rights to remedies for defective services, access to courts or liability that cannot lawfully be limited.</p>
<h2>Open source</h2>
<p>The separately published <a href="https://github.com/cogniloom/dayguild">Dayguild software</a> is available under the <a href="https://github.com/cogniloom/dayguild/blob/main/LICENSE">Apache License 2.0</a>. These hosted-service terms do not change that license. Third-party software retains its own licenses.</p>
"""

IMPRINT = f"""
<p class="notice-date">Updated {DATE}</p>
<h2>Service provider</h2>
<p>Dayguild is operated by {OPERATOR}. The company is a private limited company registered in the Estonian Commercial Register.</p>
<dl class="operator">
<div><dt>Company</dt><dd>teraniq OÜ</dd></div>
<div><dt>Registry code</dt><dd><a href="https://ariregister.rik.ee/eng/company/17394227/teraniq-O%C3%9C">17394227 · Estonian e-Business Register</a></dd></div>
<div><dt>Registered office</dt><dd>Ahtri tn 12<br>15551 Tallinn<br>Estonia</dd></div>
<div><dt>Contact</dt><dd>{CONTACT}</dd></div>
</dl>
<h2>Questions and support</h2>
<p>For questions about Dayguild, its website, your account or a complaint, contact {CONTACT} or write to the registered office above. Describe the issue and the part of Dayguild it concerns. Never include sign-in codes, API keys or private project data.</p>
<p>For technical help, start with the <a href="/docs/troubleshooting/">troubleshooting guide</a>. To report a security issue privately, follow our <a href="https://github.com/cogniloom/dayguild/security/policy">security policy</a>.</p>
<h2>Hosted service and open source</h2>
<p>Our <a href="/terms/">terms of service</a> cover the hosted Dayguild beta. The <a href="/privacy/">privacy policy</a> explains how we handle personal data and respond to requests. The <a href="https://github.com/cogniloom/dayguild">Dayguild source code</a> is available under the Apache License 2.0. Third-party components retain their own licenses.</p>
"""
