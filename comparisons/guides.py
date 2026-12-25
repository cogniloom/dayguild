"""Handbook content. The tuple fields are slug, title, summary and article."""
GUIDES = [
    ('start','Set up your first project','Create a Guild with Dawn and get your first task onto the board.',"""
<h2>Start with a real outcome</h2>
<p><a href="@APP@/guild/login?mode=signup">Create an account</a>, open the verification email and finish setup in the browser. Use the same address for any invitation. If someone already invited you, follow their invitation first.</p>
<p>A Guild is your private workspace. A portfolio groups projects. Each project has its own tasks, workflow and views. The public beta lets you create one Guild with one portfolio, up to five projects and three invited people.</p>
<h2>Plan with Dawn</h2>
<ol><li>Give your Guild a name and explain what you want to ship. For example, “Roll out our redesigned checkout without increasing payment failures.”</li>
<li>Answer the follow-up question, name your first project and list the roles you need. Choose Dawn only if you want to start small.</li>
<li>Define what counts as finished. For the checkout, ask for a rollout plan, a monitoring period and a rollback rule.</li>
<li>Review the answers and select <strong>Create workspace</strong>. You can use the project board before connecting Codex.</li></ol>
<h2>Create the first task</h2>
<p>Open your project and choose <strong>New item</strong>. Enter a title, expected result and due date. Save it, then open Board to see it by status. If the project already exists elsewhere, <a href="/docs/migrate/">import the tasks</a> instead.</p>
<p>To have an agent work on that first task, <a href="/docs/connect/">connect your own Codex</a>.</p>"""),
    ('projects','Manage work on the board','Organize tasks, dependencies, dates and workload across project views.',"""
<h2>Choose the right view</h2>
<p>Open a project. <strong>All work</strong> is a table for editing and filtering. <strong>Board</strong> groups items by status. Move a card between columns to change its status. <strong>Calendar</strong> shows dates. <strong>Gantt</strong> shows timing and dependencies. These views share the same records.</p>
<h2>Make the work schedulable</h2>
<ol><li>Open an item, set its assignees and enter start and due dates. Put effort estimates on the smallest tasks. Parent effort rolls up from children.</li>
<li>Link a task to its prerequisite if it must wait for another item to finish. Check the order in Gantt.</li>
<li>Review resource availability and time off in Workload. If you have scheduling permission, open <strong>Plan schedule</strong> and review the proposed dates before applying them.</li></ol>
<h2>Find and share the right slice</h2>
<p>Filter by priority or status, then choose the columns you need. Save a separate view for a recurring review. Check the item count before using <strong>Export</strong>. The export covers the entire filtered view, including subsequent pages.</p>
<p>If a card will not move, check workflow transitions, work-in-progress limits and project permissions. Ask the owner before changing a shared workflow.</p>"""),
    ('connect','Connect Codex','Pair a computer, choose your model and decide when assignments start.',"""
<p>New to Connect? Start with the <a href="/docs/install/">installation guide</a>, then <a href="/docs/pair/">pair the computer</a>. Already connected? <a href="/docs/configure/">Check system settings</a> or <a href="/docs/uninstall/">remove the runner</a>.</p>
<h2>Use your ChatGPT subscription</h2>
<ol><li><a href="/downloads/">Download Dayguild Connect</a> for your operating system. Extract the full archive or use the installation script. The desktop builds are previews. Keep operating system protections enabled.</li>
<li>Launch Connect and follow the pairing link. Sign in to your Dayguild account. Check the Guild and compare the digits in the browser with those on your computer. Only approve a pairing you started.</li>
<li>Choose <strong>Sign in with ChatGPT</strong> when prompted and finish on OpenAI’s sign-in page using an account that includes Codex. Never send anyone a pairing or device code.</li>
<li>Open <strong>Codex</strong> in Dayguild and choose <strong>Check connection</strong>. Confirm that your runner is online and the account is connected.</li></ol>
<h2>Use a hosted API key instead</h2>
<p>If hosted mode is available in your Guild, select it in Codex and use the dedicated API key field. Hosted runs use your OpenAI API account and may incur separate charges. Keep keys out of tasks, chats, notes and migration files.</p>
<h2>Set your defaults</h2>
<p>Choose a model and reasoning effort under <strong>My Codex defaults</strong>. Save your choices. Available models depend on your connection. Enable <strong>Allow background work on assignments</strong> to let task assignments use the connected account. Leave automatic closing off for human review.</p>
<p>With subscription sign-in, keep Connect running and the computer awake. A queued task can wait for a disconnected runner. Dayguild cannot power on a computer. See <a href="/docs/troubleshooting/">connection checks</a>.</p>"""),
    ('agents','Delegate to Dawn and agents','Write instructions, choose reasoning levels and review a completed assignment.',"""
<h2>Give each role one job</h2>
<p>Use <strong>Agent profiles</strong> to choose Dawn or a specialist. Describe the result you expect, how the agent should use the supplied information and when to ask for help. Save the profile. A one-time model choice takes precedence over the agent profile, which takes precedence over Codex defaults.</p>
<blockquote>As release reviewer, identify missing rollback criteria in the supplied launch plan. Ask for the missing information. Do not invent traffic figures.</blockquote>
<h2>Assign and review</h2>
<ol><li>Check your <a href="/docs/connect/">Codex connection</a> and enable background work if you want automatic starts.</li>
<li>Open a task. Add the source material and the acceptance criteria. Choose the agent as assignee and save.</li>
<li>Open <strong>Dawn → Conversations &amp; assignments</strong> to follow progress. Answer questions in context. Review the result before approving it or giving another specialist a follow-up.</li></ol>
<h2>Know what a board assignment can do</h2>
<p>Background assignments work in read-only mode with the task and supplied project context. They can prepare plans, analyze pasted information and draft responses. By default they cannot inspect local files. A <a href="/docs/project-files/">local file grant</a> can provide selected snapshots for review. Board assignments cannot directly patch your repository or deploy software. Verify facts and proposed actions yourself.</p>"""),
    ('memory','Give Dawn project memory','Choose a Rembero note and control what your agents can reuse.',"""
<h2>Connect your account</h2>
<p>In <strong>Your guild</strong>, choose <strong>Connect Rembero</strong>. Review the Dayguild authorization screen. Dayguild supplies account identity details after authorization. If you already have a separate account, sign in at Rembero first and follow the linking prompts. Choosing <strong>Not now</strong> leaves the integration optional.</p>
<h2>Share one decision</h2>
<ol><li>Choose <strong>Choose a note for Dawn</strong>. Select the project and note in Rembero.</li>
<li>Read the preview in Dayguild. Confirm the Guild, revision and complete text. Only share content you may send to your model provider.</li>
<li>Confirm sharing. Ask Dawn to plan a rollout using your approved decision, such as limiting the first group to 5% of shoppers.</li></ol>
<p>Each member can share one snapshot per Guild. Editing or deleting the source does not update that snapshot. Choose <strong>Replace snapshot</strong> to refresh it or <strong>Stop sharing</strong> to remove it from future context. Earlier outputs and copies already sent may still contain the text.</p>
<h2>Use Rembero in standalone Codex</h2>
<p>Under <strong>Rembero for standalone Codex</strong>, download and extract the plugin. Open Plugins in Codex, add the extracted folder as a local marketplace, then install Rembero. Sign in with Dayguild and review the requested project access. Start a new chat. This separate permission does not share a note with Dawn.</p>"""),
    ('members','Members and account security','Invite people, switch Guilds and protect your account with passkeys or TOTP.',"""
<h2>Invite a teammate</h2>
<p>As the owner, open <strong>Your guild → Members</strong>. Enter the guest’s email address and choose <strong>Send invitation</strong>. The recipient has 48 hours to accept with that email address. A new Guild can include three guests in the public beta.</p>
<p>Use <strong>Switch guilds</strong> to confirm where you are before you import or export work. Select <strong>Remove</strong> next to a member to end their membership. Removing a member does not recall copies they already downloaded.</p>
<h2>Secure your sign-in</h2>
<p>Open <strong>Your guild → Account security</strong>. Use a unique password. Follow the prompts to register a passkey on a trusted device or set up an authenticator and verify its current code. Keep a working sign-in method when changing devices.</p>
<h2>When access changes</h2>
<p>Unpair retired computers under Codex. Review API tokens, integrations and downloaded files separately. Use the contact details in the <a href="/privacy/">privacy policy</a> for account and data requests. Never include a password, authentication code or private export.</p>"""),
    ('notifications','Set up notifications','Choose in-app, email and device alerts for work that needs you.',"""
<h2>Keep track of replies</h2>
<p>Open <strong>Notifications</strong>, read an update and choose <strong>Mark as read</strong>. For email, select <strong>Email updates</strong> under Delivery and save preferences.</p>
<h2>Get push on a device</h2>
<ol><li>Use a supported browser or installed app. On iPhone, use Add to Home Screen and reopen Dayguild from its icon.</li>
<li>Open Notifications on that device and choose <strong>Enable on this device</strong> if available. Allow notifications in the system prompt.</li>
<li>Check notification permissions and Focus settings if alerts are quiet. Repeat on each device. Push shows a generic activity alert. Open Dayguild to view the details.</li></ol>
<p>To stop alerts, disable delivery on the device and review its system permissions. Email preferences are separate.</p>"""),
    ('troubleshooting','Troubleshoot common problems','Find a fix for setup, sign-in, offline workers, missing tasks, alerts and outdated memory.',"""
<h2>What went wrong?</h2>
<ul><li><a href="/docs/install-errors/">Connect will not install or open</a> · command missing, blocked download, checksum or engine error</li>
<li><a href="/docs/connection-errors/">Computer offline or sign-in expired</a> · pairing link, device code, account authorization or network</li>
<li><a href="/docs/autostart/">Connect stopped after restart</a> · inspect the startup entry for your operating system</li>
<li><a href="/docs/assignment-errors/">An agent is stuck</a> · queued, waiting for you, failed, blocked or uncertain</li>
<li><a href="/docs/access-errors/">Cannot sign in to Dayguild</a> · email, passkeys, invitations or the wrong Guild</li>
<li><a href="/docs/notification-errors/">Alerts are missing</a> · inbox, email, phone and browser permissions</li>
<li><a href="/docs/uninstall/">A copy still runs after removal</a> · remove the startup entry and check which launcher remains</li></ul>
<h2>An assignment is waiting</h2>
<p>Check the active Guild, the assignee and <strong>Codex → Check connection</strong>. Start Connect on the paired computer. Check that the device is online, the sign-in is current and background work is enabled. Check the account’s usage window. An uncertain result warrants reviewing the existing run before retrying.</p>
<h2>An import looks incomplete</h2>
<p>Open the destination project, clear search and filters and check All work. Compare the number of skipped duplicates with the source. If a batch stopped, review operation history. Earlier confirmed batches stay saved. Preview the same file with duplicate skipping enabled and inspect the remainder.</p>
<p>For a date error, set day-first or month-first in File settings. For unsupported dates, save them as YYYY-MM-DD. For empty titles, choose the correct title column. Target projects with required custom fields may reject flat imports.</p>
<h2>Dawn used an older decision</h2>
<p>Check the shared revision in Your guild. Use Replace snapshot to share a new revision. Ask a fresh question after replacing it. The standalone plugin has separate permissions.</p>
<h2>More help</h2>
<p>Include your operating system, CPU architecture, browser, installation method, approximate time with time zone, what you tried and the exact error with private details removed. Exclude tokens, codes, full logs, private links and project data. For account help <a href="/imprint/">contact support</a>.</p>
<p>For reproducible software issues, visit <a href="https://github.com/cogniloom/dayguild/issues">GitHub issues</a>. Use fabricated examples. For sensitive issues, use the repository’s <a href="https://github.com/cogniloom/dayguild/security/policy">security policy</a> instead.</p>"""),
]
