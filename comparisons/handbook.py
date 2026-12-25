"""Operational articles for the public handbook. The code samples use the selected site build."""
from html import escape
import re

ARTICLES = []

def article(slug, title, lead, body):
    # Escape both shell examples and user-entered values before rendering.
    def code(match):
        language, command = match.groups()
        return (f'<div class="snippet"><span>{escape(language)}</span>'
                f'<pre><code>{escape(command)}</code></pre></div>')
    body = re.sub(r'^:::([^\n]+)\n(.*?)\n:::$', code, body, flags=re.M | re.S)
    ARTICLES.append((slug, title, lead, body))


article('install', 'Install Dayguild Connect', 'Choose the right download, pair your computer and check that Dawn can answer you.', """
<p>To plan projects and invite people, <a href="@APP@/">open Dayguild in a browser</a>. Install Connect if you want to run agents on a computer you control using your own Codex subscription. It includes the Codex engine. You can install before you create an account.</p>
<h2>Choose your computer</h2>
<ul>
<li><a href="/docs/install-windows/">Windows x64 or ARM64</a> · Install from PowerShell or extract a ZIP. Check Settings → System → About first.</li>
<li><a href="/docs/install-mac/">Mac with Apple silicon</a> · Use Terminal or the app bundle. This preview is unsigned. Intel Macs do not have a prebuilt package.</li>
<li><a href="/docs/install-linux/">Linux x86-64</a> · Use Bash or extract a tar archive. You can pair without a graphical desktop.</li>
<li><a href="/docs/headless/">A private computer without a display</a> · Open the pairing link on another device. Only use a machine you control.</li>
</ul>
<p>On a phone, use the <a href="/docs/mobile/">web app</a> to manage your work. The runner stays on a supported computer. You can also choose hosted API access in Codex when available. That uses separate API billing.</p>
<h2>Know when setup is complete</h2>
<ol><li>Start Connect. Compare the eight digits shown locally with the digits in Dayguild. Only approve the request if you started it.</li>
<li>Finish the separate OpenAI sign-in. Under <strong>Codex</strong>, check the connection and save your defaults.</li>
<li>Open <strong>Dawn</strong> and ask “Give me three questions to ask before a release.” A reply confirms the connection works. This uses some of your Codex allowance.</li></ol>
<p>Keep the runner open. To start assignments automatically, <a href="/docs/configure/">configure background work</a>. To resume after a reboot, <a href="/docs/autostart/">enable start at login</a>. They are independent settings.</p>
<h2>Already installed?</h2>
<p><a href="/docs/update/">Update without losing your pairing</a>, <a href="/docs/uninstall/">remove Connect</a> or <a href="/docs/troubleshooting/">find a fix by symptom</a>.</p>""")

article('install-windows', 'Install on Windows', 'Choose x64 or ARM64, install for your Windows user and verify the command in PowerShell.', r"""
<h2>Check the system type</h2>
<p>Open <strong>Settings → System → About</strong>. Under Device specifications, look for System type. Choose x64 for a 64-bit Intel or AMD processor and ARM64 for an ARM-based processor. Use a local drive under your own Windows account. The preview is unsigned. If your organization blocks the publisher, keep its security policy in place and contact your administrator.</p>
<h2>Install with PowerShell</h2>
<p>Open a regular PowerShell terminal in a new, empty folder. Download the installer and inspect it before running it.</p>
:::PowerShell
Invoke-WebRequest -UseBasicParsing -Uri https://@SITE@/install.ps1 -OutFile .\install.ps1
Get-Content -LiteralPath .\install.ps1
:::
<p>Run the script. It detects your processor, downloads the matching archive and checks its SHA-256 digest.</p>
:::PowerShell
.\install.ps1
:::
<p>Open a new PowerShell window and run these two commands. The first should resolve to your user’s Programs folder. The second starts Connect.</p>
:::PowerShell
Get-Command @CLI@ | Select-Object -ExpandProperty Source
@CLI@
:::
<p>The script installs under <code>%LOCALAPPDATA%\Programs\@WINAPP@\bin</code> and adds that directory to your user Path. The <code>-DownloadOnly</code> option saves a verified ZIP in the current folder without installing. To download specifically for an ARM device, use <code>.\install.ps1 -DownloadOnly -Architecture arm64</code>.</p>
<h2>Install from the ZIP</h2>
<ol><li>On the <a href="/downloads/">download page</a>, choose Windows x64 or Windows ARM64. You can <a href="/docs/verify-download/">verify the archive</a> before opening it.</li><li>Choose <strong>Extract All</strong>. Put the whole extracted folder in a permanent location on a local drive. Keep the engine folder and helper scripts together.</li><li>Open <strong>Dayguild Connect.exe</strong> inside the folder. Leave its window open while it works.</li></ol>
<p>Manual installs do not add a short command to Path. From the extracted folder use <code>&amp; ".\Dayguild Connect.exe" resume</code> when you return.</p>
<h2>Finish and verify</h2>
<p>Follow the <a href="/docs/pair/">pairing guide</a>. After authorization you should see the connection in Codex. For a missing command, blocked script, or launch error, see <a href="/docs/install-errors/">installation fixes</a>.</p>""")

article('install-mac', 'Install on macOS', 'Set up the Apple silicon preview in Terminal or open the extracted app in Finder.', r"""
<h2>Check your Mac</h2>
<p>Open the Apple menu → About This Mac. Look for an Apple chip. In a native Terminal session, <code>uname -m</code> should print <code>arm64</code>. If you see x86_64 on an Apple silicon Mac, check whether Terminal is running under translation. There is no Intel Mac download.</p>
<h2>Use Terminal</h2>
<p>In an empty directory, download the Bash installer. Inspect the script, then press Q to exit the viewer.</p>
:::Terminal
curl -fsS https://@SITE@/install.sh -o install.sh
less install.sh
:::
<p>Run it as your own user. The installer uses the system archive tool and checks the package digest. You do not need administrator access.</p>
:::Terminal
bash install.sh
"$HOME/.local/bin/@CLI@"
:::
<p>The launcher points into a versioned directory within <code>~/.local/share/@CLI@-connect/</code>. If the full path works but the short command does not, <a href="/docs/configure/">add your local bin directory to PATH</a>.</p>
<h2>Use Finder instead</h2>
<ol><li>Get the <a href="/downloads/">Apple silicon ZIP</a>. Double-click to extract it.</li><li>Move the app and its adjacent helper files together into a permanent folder. Open <strong>Dayguild Connect.app</strong> in Finder.</li><li>If macOS blocks launch, leave the protection enabled. The preview lacks Developer ID signing and notarization. Ask your administrator about approved alternatives or use a supported computer you control.</li></ol>
<p>For a manual installation, run the launcher from the directory containing the app bundle when a guide calls for the command line.</p>
:::Terminal
"./Dayguild Connect.app/Contents/MacOS/dayguild-worker" resume
:::
<h2>Next steps</h2>
<p>Complete <a href="/docs/pair/">the two sign-ins</a> on the first launch. Use the resume command only after pairing. For a persistent connection, <a href="/docs/autostart/">configure the LaunchAgent</a>.</p>""")

article('install-linux', 'Install on Linux', 'Install the x86-64 package, run it from a desktop or terminal, and check your first connection.', r"""
<h2>Check the machine</h2>
<p>Run <code>uname -m</code> and look for <code>x86_64</code> or <code>amd64</code>. The Bash installer needs curl, tar and sha256sum or shasum. Run it from a regular account with a private home directory. For the graphical launcher, use a desktop session with xdg-open and Zenity.</p>
<h2>Install the command</h2>
<p>Download the installer in an empty directory. Review the script before running it. The script selects the Linux package and verifies the archive against the pinned checksum.</p>
:::Bash
curl -fsS https://@SITE@/install.sh -o install.sh
less install.sh
:::
:::Bash
bash install.sh
readlink "$HOME/.local/bin/@CLI@"
:::
<p>The link should point inside <code>~/.local/share/@CLI@-connect/release-…/Dayguild Connect/</code>. Launch the worker with its full path.</p>
:::Bash
"$HOME/.local/bin/@CLI@"
:::
<h2>Use a manual download</h2>
<p>Download <strong>Linux x86-64</strong> and its checksum from <a href="/downloads/">Downloads</a>. Open the download directory and verify the file. Extract into a fresh folder you own.</p>
:::Bash
sha256sum -c linux-amd64.tar.gz.sha256
:::
<p>Continue only after an OK result.</p>
:::Bash
tar -xzf linux-amd64.tar.gz
cd "Dayguild Connect"
./dayguild-worker
:::
<p>You can also open <strong>Start Dayguild Connect</strong> from a desktop file manager. Keep the bundled codex executable beside the worker. If there is no desktop session, use <code>./dayguild-worker --headless</code>.</p>
<h2>Check the result</h2>
<p>After <a href="/docs/pair/">pairing</a>, leave the terminal open while you check Codex in Dayguild. Ctrl+C stops the foreground worker. To run it after signing in again, see <a href="/docs/autostart/">systemd user startup</a>.</p>""")

article('verify-download', 'Verify a download', 'Check the package name and SHA-256 digest before extracting an archive.', r"""
<h2>Get both files</h2>
<p>Open <a href="/downloads/">Downloads</a> and save the archive and the SHA-256 link on the same row. Place both files in the same folder and keep their original names. Open a terminal there. The Bash and PowerShell installers already compare the downloaded archive with a digest stored in the script.</p>
<h2>Windows</h2>
<p>For x64 run the following. Substitute <code>windows-arm64.zip</code> for the other architecture.</p>
:::PowerShell
$package = 'windows-amd64.zip'
$expected = (Get-Content -LiteralPath "$package.sha256" -Raw).Trim().Split(' ')[0]
(Get-FileHash -LiteralPath $package -Algorithm SHA256).Hash -eq $expected
:::
<p>The last line must be <strong>True</strong>.</p>
<h2>macOS</h2>
:::Terminal
shasum -a 256 -c darwin-arm64.zip.sha256
:::
<h2>Linux</h2>
:::Bash
sha256sum -c linux-amd64.tar.gz.sha256
:::
<p>Look for <strong>OK</strong>. If verification fails, stop and download both files again from the same release. A matching digest verifies the archive against the supplied checksum. It does not establish operating system publisher trust. Follow any security warnings on your device.</p>""")

article('pair', 'Pair your computer and sign in', 'Connect Dayguild to your computer, then authorize Codex using your own account.', """
<h2>1. Approve your computer</h2>
<ol><li>Start the installed app. On a new installation Connect opens Dayguild in the default browser. In headless mode, open the printed link yourself.</li><li>Sign in to Dayguild. Check the Guild shown. If it is the wrong one, cancel the request, switch to the intended Guild and start again.</li><li>Compare all eight digits with the local prompt. If they differ, cancel. If they match and you initiated the connection, read the permissions, check the confirmation boxes and select <strong>Authorize and connect</strong>.</li></ol>
<p>The Dayguild pairing request expires after ten minutes. Keep the computer online. An existing pairing must be unpaired before you can replace it.</p>
<h2>2. Authorize your Codex account</h2>
<p>Return to <strong>Codex</strong> in Dayguild. Open <strong>Sign in with ChatGPT</strong> when the OpenAI device code appears. Verify the destination and use the code on the OpenAI authorization page. Choose your own account with Codex access. Never share the code with support, a colleague or an agent.</p>
<h2>3. Test the connection</h2>
<p>Return to Dayguild, choose <strong>Check connection</strong> and look for a connected account and an available model. Ask Dawn a short question. A task assignment requires a separate <a href="/docs/configure/">background work setting</a>.</p>
<h2>Return another day</h2>
<p>Open Connect normally to reuse the current pairing. <code>@CLI@ resume</code> explicitly resumes without a browser. Use <code>@CLI@ connect</code> only when you need a fresh link. See <a href="/docs/connection-errors/">pairing and sign-in fixes</a> for missing or expired codes.</p>""")


article('configure', 'Configure Connect on your system', 'Set up the command path, locate private files and decide which work can run while you are away.', r"""
<h2>Check which copy will run</h2>
<p>Use the same operating system account for installation, pairing and automatic startup. Start in a new terminal. On Windows the installer adds its bin directory to the user Path. The following lists every matching executable in search order.</p>
:::PowerShell
Get-Command @CLI@ -All | Select-Object -ExpandProperty Source
:::
<p>On Linux and macOS, check the installed link and the command your shell will run.</p>
:::Bash
readlink "$HOME/.local/bin/@CLI@"
command -v @CLI@
:::
<p>If only the link appears, add the following line once to your interactive shell settings, usually <code>~/.zshrc</code> for Zsh or <code>~/.bashrc</code> for Bash. Open a new terminal and check again. Run it directly to try it for just this session.</p>
:::Bash
export PATH="$HOME/.local/bin:$PATH"
:::
<p>A manual download has no short command. Use the <a href="/docs/commands/">executable in your extracted folder</a>. Never copy the executable out on its own.</p>
<h2>Find the private profile</h2>
<p>For this site’s downloads, open <code>%LOCALAPPDATA%\@WINSTATE@\</code> in Windows Explorer or <code>~/.local/share/@STATE@/</code> in Finder’s Go to Folder or your Linux file manager. Each paired worker keeps its own state. The <code>studio</code> subfolder has separate history and sign-in data. Keep these folders local, private and out of shared drives. Do not copy a pairing to a second computer.</p>
<h2>Choose what starts automatically</h2>
<ol><li>In Dayguild open <strong>Codex → My Codex defaults</strong>. Choose a model and reasoning effort. Save your changes.</li>
<li>To let assigned work use your account, check <strong>Allow background work on assignments</strong>. Leave it off to use Dawn interactively without automatic starts. Keep automatic closing off if you want to inspect results first.</li>
<li>To keep the runner available after signing in to this computer, enable <a href="/docs/autostart/">start at login</a>. This setting belongs to the computer. Changing it does not change your account preferences.</li></ol>
<h2>Check network and file access</h2>
<p>Connect makes outbound HTTPS requests. It needs access to <a href="@APP@/">the Dayguild app</a> and OpenAI. Leave inbound ports closed. On managed networks ask the administrator to allow long requests. Use <a href="/docs/headless/">headless mode</a> when there is no desktop. To supply specific local text files for one project, use a <a href="/docs/project-files/">file grant</a>.</p>""")

article('commands', 'Connect command reference', 'Start, pair, resume or stop a worker from a terminal. See which commands open a browser.', r"""
<h2>Choose your launcher</h2>
<p>Examples assume an <a href="/docs/install/">installer</a> set up <code>@CLI@</code>. With a manual download, open a terminal in the extracted folder and replace the first word with the launcher for your system.</p>
<ul><li>PowerShell on Windows · <code>&amp; ".\Dayguild Connect.exe"</code></li><li>Terminal on macOS · <code>"./Dayguild Connect.app/Contents/MacOS/dayguild-worker"</code></li><li>Linux · <code>./dayguild-worker</code></li></ul>
<h2>Choose one command</h2>
<dl>
<dt><code>@CLI@</code></dt><dd>Resume the current pairing. With no pairing, open the browser to create one.</dd>
<dt><code>@CLI@ connect</code></dt><dd>Request a new link. Use this after unpairing a previous computer.</dd>
<dt><code>@CLI@ connect @APP@ --headless</code></dt><dd>Display a pairing link in the terminal for use on another device. Only use the HTTPS origin for your trusted Dayguild installation.</dd>
<dt><code>@CLI@ resume</code></dt><dd>Run the saved worker without opening a browser. If you see “No current pairing”, start with connect.</dd>
<dt><code>@CLI@ autostart enable</code></dt><dd>Register this program at the current path for the next sign-in.</dd>
<dt><code>@CLI@ autostart disable</code></dt><dd>Remove automatic startup and stop the supervised worker.</dd>
<dt><code>@CLI@ studio</code></dt><dd>Open <a href="/docs/studio/">Studio</a> in an interactive terminal with its own profile.</dd>
</dl>
<h2>Check or stop the process</h2>
<p>Use <strong>Codex → Check connection</strong> in the app. Running the launcher again can start another worker. After current work finishes, press Ctrl+C in a foreground worker terminal. In Studio enter <code>quit</code>. For permanent removal follow <a href="/docs/uninstall/">Uninstall Connect</a>.</p>""")

article('autostart', 'Start Connect at login', 'Enable, verify and disable startup with Windows Run, a Mac LaunchAgent or a systemd user service.', r"""
<h2>Before enabling startup</h2>
<p>Finish <a href="/docs/pair/">pairing</a> and place the full bundle in its permanent location. Startup saves an absolute path and resumes an existing pairing. Enable only one installation per user. Preview and public builds share the startup entry. Disable it before moving the folder or switching builds.</p>
:::Terminal or PowerShell
@CLI@ autostart enable
:::
<p>With a manual download open the <strong>Enable start at login</strong> helper beside the program. Windows helpers end in .cmd, macOS in .command and Linux in .sh. Finish any active work, stop the foreground copy and sign out of your operating system. Sign in again. Open Dayguild in the browser and choose <strong>Codex → Check connection</strong> without launching another copy.</p>
<h2>Windows</h2>
<p>The Run entry starts a hidden supervisor when you log in. Check that the following value points to the current extracted program. Also check Startup apps in Windows Settings if it does not run.</p>
:::PowerShell
Get-ItemPropertyValue -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run' -Name 'Dayguild Connect'
:::
<h2>macOS</h2>
<p>Look for <code>~/Library/LaunchAgents/com.teraniq.dayguild.connect.plist</code>. After signing back in, check the LaunchAgent in Terminal. Keep the output private.</p>
:::Terminal
launchctl print "gui/$(id -u)/com.teraniq.dayguild.connect"
:::
<h2>Linux</h2>
<p>This needs systemd running for your user. Find the unit in <code>~/.config/systemd/user/dayguild-connect.service</code>. Check for an active service after logging in.</p>
:::Bash
systemctl --user status dayguild-connect.service
:::
<p>Without a user service manager, start <code>@CLI@ resume</code> in your session instead.</p>
<h2>Stop automatic startup</h2>
<p>Use <strong>Disable start at login</strong> or run the following command as the same user. Stop a foreground instance separately with Ctrl+C.</p>
:::Terminal or PowerShell
@CLI@ autostart disable
:::
<p>The supervisor can retry a crash after about 30 seconds. It cannot wake a sleeping machine or restore revoked authorization. If startup fails, disable it and run <code>@CLI@ resume</code> in a terminal to see the error. See <a href="/docs/connection-errors/">connection fixes</a>.</p>""")

article('update', 'Update or move Connect', 'Replace your installation, restore automatic startup and confirm the right copy is running.', r"""
<h2>Prepare the old copy</h2>
<ol><li>Check <strong>Dawn → Conversations &amp; assignments</strong> for active work. Let it finish. Temporarily disable background assignments under Codex if needed.</li><li>Use <a href="/docs/autostart/">Disable start at login</a> if enabled. Stop any foreground worker. Enter <code>quit</code> in Studio.</li><li>Keep the <a href="/docs/configure/">private profile folder</a> in place. To keep using the same account on this computer, leave the current pairing intact.</li></ol>
<h2>Replace the program</h2>
<ul><li><strong>Bash or PowerShell install</strong> · Download a fresh installer from <a href="/downloads/">Downloads</a>. Each script pins a particular build. Inspect it and repeat the <a href="/docs/install/">install steps</a> for your operating system. Check the command path in a new terminal.</li>
<li><strong>ZIP or tar archive</strong> · Verify the checksum, extract the complete new package into a fresh directory and keep it there. Mixing files from different builds can leave you with an incompatible engine.</li></ul>
<h2>Confirm the update</h2>
<p>Open the new copy. In <strong>Codex</strong>, choose <strong>Check connection</strong>. Once online, restore your assignment preference, re-enable startup from the new copy and verify it after your next login. Remove the old version only after testing the new one.</p>
<h2>Moving computers</h2>
<p>On the old machine, <a href="/docs/uninstall/">disconnect, unpair and remove Connect</a>. Install on the new machine and pair again. Plan time for a new OpenAI authorization. Studio history is stored on the old machine, so keep any work you still need before removing its profile.</p>""")

article('uninstall', 'Uninstall Dayguild Connect', 'Stop automatic startup, revoke access and remove the app on Windows, macOS or Linux. Decide what to keep.', r"""
<h2>1. Choose what to keep</h2>
<p><strong>Reinstalling on this computer?</strong> Keep your pairing and profile. Skip revocation and follow <a href="/docs/update/">the update instructions</a>. To just pause work, turn off background assignments under Codex and stop the worker.</p>
<p><strong>Removing this computer permanently?</strong> First let active assignments finish. While Connect is still running, open <strong>Codex</strong> in Dayguild, choose <strong>Disconnect</strong> if available and wait for the account to show as disconnected. Choose <strong>Unpair</strong>. Check that the runner now shows as unpaired. If the machine is lost, unpair from another trusted device immediately and review your provider sessions. Unpairing cannot erase remote files.</p>
<p>If you used Studio, open it separately, enter <code>logout</code>, confirm and enter <code>quit</code>. Save any proposals or notes you want to keep.</p>
<h2>2. Remove automatic startup</h2>
<p>If you enabled it, run this before deleting the program. For manual installs, use <strong>Disable start at login</strong> in the extracted folder.</p>
:::Terminal or PowerShell
@CLI@ autostart disable
:::
<p>Stop any foreground copies with Ctrl+C. If you already deleted the app, restore the same download in its original location to run the disable helper. <a href="/docs/autostart/">Check the startup entry</a> under the same operating system user.</p>
<h2>3. Remove the program</h2>
<p><strong>Manual ZIP or tar install, any platform</strong> · Move the extracted app folder and the helpers you unpacked to the Recycle Bin or Trash. Keep other files in the parent folder. Skip to step 4.</p>
<h3>Windows PowerShell install</h3>
<ol><li>Search Windows for <strong>Edit environment variables for your account</strong>. In User variables choose <strong>Path → Edit</strong>. Remove only the entry for <code>%LOCALAPPDATA%\Programs\@WINAPP@\bin</code>. It may be shown as an expanded path.</li>
<li>In File Explorer open <code>%LOCALAPPDATA%\Programs</code>. Check the <code>@WINAPP@</code> folder for the installer’s <code>.dayguild-install</code> marker in bin and any previous versions. Move just the Connect installation folder to the Recycle Bin.</li><li>Open a new PowerShell window. This check should return no command. If one appears, inspect its location before removing anything else.</li></ol>
:::PowerShell
Get-Command @CLI@ -ErrorAction SilentlyContinue
:::
<h3>macOS or Linux Bash install</h3>
<p>Check where the launcher points.</p>
:::Bash
readlink "$HOME/.local/bin/@CLI@"
:::
<p>Only proceed if the target is inside <code>~/.local/share/@CLI@-connect/release-…/</code>. In Finder use Go → Go to Folder. In a Linux file manager show hidden files. Move the link <code>~/.local/bin/@CLI@</code> and the directory <code>~/.local/share/@CLI@-connect/</code> to Trash. Keep the shared <code>bin</code> and <code>share</code> folders and any PATH setting used by other software. Open a fresh terminal. This check should print nothing.</p>
:::Bash
command -v @CLI@
:::
<h2>4. Optional permanent data removal</h2>
<p>By default, leave the profile in place. To delete local sign-ins, pairing state, proposals and Studio history for <strong>all pairings of this build under your user</strong>, review the following directory first. Once you empty the Trash the local history may be unrecoverable.</p>
<ul><li>Windows · <code>%LOCALAPPDATA%\@WINSTATE@\</code></li><li>macOS and Linux · <code>~/.local/share/@STATE@/</code></li></ul>
<p>Move only that profile folder to the Recycle Bin or Trash. Leave your independent Codex home, repositories and other Dayguild builds alone. Removing Connect leaves your Dayguild account, Guild and cloud tasks intact. See the <a href="/privacy/">privacy policy</a> for account data requests.</p>""")


article('mobile', 'Use Dayguild on a phone', 'Install the web app, follow a run and manage notifications away from your desk.', """
<h2>Install the web app</h2>
<p>Open <a href="@APP@/">the Dayguild app</a> in your phone’s browser. Sign in, choose the correct Guild and check that you see your projects. Use this signed-in app page for your home screen shortcut.</p>
<ul><li><strong>iPhone or iPad</strong> · In Safari, tap Share or find Share in the page menu. Tap Add to Home Screen. Enable Open as Web App if offered, then tap Add. See <a href="https://support.apple.com/guide/iphone/open-as-web-app-iphea86e5236/27/ios/27">Apple’s illustrated instructions</a>.</li><li><strong>Android</strong> · In Chrome, open the browser menu. Choose Install and create shortcut → Install. In some versions, look for Install app or Add to Home screen. See <a href="https://support.google.com/chrome/answer/9658361?co=GENIE.Platform%3DAndroid&amp;hl=en">Chrome’s web app instructions</a>.</li></ul>
<p>Launch from the new icon and sign in again if asked. A home screen shortcut may open a normal browser tab. Push availability depends on the device, browser and installation.</p>
<h2>Respond to a run</h2>
<p>Open Notifications, then find the work under Dawn. A run marked <strong>Waiting for you</strong> needs an answer. Open the linked task to check its requirements before answering. Keep the paired computer awake. A phone can send instructions and review results while the computer handles the model session.</p>
<h2>Manage alerts and remove the app</h2>
<p>Choose <strong>Notifications → Enable on this device</strong> when available. If no alert arrives, <a href="/docs/notification-errors/">check the delivery settings</a>. To remove the app, turn off alerts, sign out, then use your phone’s remove or uninstall action on its icon. This leaves the Guild and paired computers unchanged. An offline page cannot submit edits. Reconnect and verify work before leaving.</p>""")

article('headless', 'Pair without a desktop', 'Run a personal worker in a terminal and authorize it from a separate browser.', r"""
<h2>Choose a private computer</h2>
<p>Use a computer you exclusively control, with a persistent private home folder and outbound internet access. Avoid shared shells, team service accounts, public build logs and ephemeral workspaces. For a container, follow the <a href="/docs/docker-runner/">private Docker runner guide</a>.</p>
<h2>Pair in the terminal</h2>
<p>After <a href="/docs/install/">installing Connect</a>, open a private terminal on the runner. For a new pairing, run this once.</p>
:::Terminal or PowerShell
@CLI@ connect @APP@ --headless
:::
<ol><li>Keep the terminal open. Open the printed HTTPS link in a trusted browser on your phone or another computer. Check the hostname against <code>@APP@</code>.</li><li>Sign in to Dayguild. Confirm the Guild and compare the eight digits with the terminal. Authorize only your own matching request within ten minutes.</li><li>Complete the separate <a href="/docs/pair/">ChatGPT authorization</a>. Look for “Dayguild Connect is running.” in the terminal and check the connection under Codex.</li></ol>
<h2>Keep it running</h2>
<p>Closing a remote terminal can end its foreground worker. Use <a href="/docs/autostart/">start at login</a> where supported. For a manual restart, sign in as the same user and run the command below. It resumes without opening a browser.</p>
:::Terminal or PowerShell
@CLI@ resume
:::
<p>The environment setting <code>DAYGUILD_HEADLESS=1</code> also suppresses opening the browser for automatic pairing. You still need to approve the request. If the command reports no current pairing, check the active user and installation before trying to pair again.</p>""")

article('project-files', 'Share selected project files', 'Give a personal worker a narrow, temporary set of text snapshots and review any proposed edits locally.',r"""
<h2>Choose a safe test</h2>
<p>Start with a separate directory containing only non-sensitive sample files. This is an advanced opt-in for personal assignment runs. Content goes to the model provider and can appear in responses shared in your Guild. Leave out credentials, access tokens, customer files and confidential code.</p>
<ol><li>Open your project and copy the identifier immediately after <code>#base/</code> and before the next slash in its URL. Use the actual project ID, even if the display name is similar.</li><li>Choose an absolute, canonical directory on the runner. Avoid the filesystem root and symbolic links. Put <code>brief.md</code> and <code>scope.txt</code> directly inside.</li><li>Finish active work. Stop any other worker and disable <a href="/docs/autostart/">automatic startup</a> during the test.</li></ol>
<h2>Run with a temporary grant</h2>
<p>Replace the sample ID and path before starting. On Linux and macOS the variables below apply only to this command.</p>
:::Bash
DAYGUILD_PROJECT_ID='replace-with-project-id' \
DAYGUILD_PROJECT_PATH='/absolute/path/to/sample' \
DAYGUILD_PROJECT_FILES='brief.md,scope.txt' \
@CLI@ resume
:::
<p>On Windows use a new PowerShell window. Close it after the exercise to discard the environment variables.</p>
:::PowerShell
$env:DAYGUILD_PROJECT_ID = 'replace-with-project-id'
$env:DAYGUILD_PROJECT_PATH = 'C:\Projects\Sample'
$env:DAYGUILD_PROJECT_FILES = 'brief.md,scope.txt'
@CLI@ resume
:::
<h2>Test the boundaries</h2>
<p>In that project assign a task asking for a summary of the two test files. Matching task runs receive the snapshots. A Dawn chat or a task in another project does not receive this grant. A task description cannot add another path.</p>
<p>If you see “Check local project grant, filenames and file sizes”, use up to 12 comma-separated filenames with no spaces or subdirectories. Start each name with a letter or digit and use only ASCII letters, digits, periods, underscores and hyphens. Supported endings are .md, .txt, .go, .ts, .css, .html, .py, .rs, .js, .swift and .kt. Use regular UTF-8 files with no NUL bytes and a combined size of at most 32,768 bytes.</p>
<h2>Inspect the result and end access</h2>
<p>When a run proposes file changes, inspect <code>pair-…/state/proposal-….json</code> beneath the <a href="/docs/configure/">private profile</a>. Compare the suggested content with the current original and apply only reviewed changes yourself. The runner leaves original files untouched.</p>
<p>Stop with Ctrl+C, close the terminal and resume from a clean session without the variables. Restore startup if needed. This ends future access. Earlier snapshots may already have been processed.</p>""")

article('models', 'Choose a model and reasoning effort', 'Set personal defaults, override them for Dawn or one specialist, and test a different setting for one run.', """
<h2>Start with an available model</h2>
<p>In <strong>Codex</strong>, choose <strong>Check connection</strong>. Wait for your account and model list to load. Under <strong>My Codex defaults</strong>, select an available model and one of its listed effort levels. Choose <strong>Save defaults</strong>. The list depends on the runner and provider account. A teammate’s list can differ.</p>
<h2>Adjust one role</h2>
<p>Open <strong>Agent profiles</strong> and select Dawn or a specialist. Set only the fields you want to override. For example, leave Dawn on the default model for planning conversations, then give a release reviewer a higher supported effort for checking a complex rollout. Save the profile.</p>
<p>For each setting, Dayguild uses a one-time choice first, then the agent profile and finally your personal defaults. Clear the override to inherit again. When changing models, verify the effort is valid for the new model.</p>
<h2>Test before changing the team’s workflow</h2>
<p>Try a small task with a verifiable answer, such as “List the missing dates in this launch checklist.” Compare the response against your own list. Use a one-time override to see whether additional effort changes a useful result. Higher effort may take longer and consume more usage.</p>
<p>For failed runs, review <strong>Run settings &amp; retry</strong> and select a supported model before resubmitting. A retry can consume additional quota. <a href="/docs/studio/">Local Studio</a> has its own model selection.</p>""")

article('review', 'Guide and review a run', 'Answer a question, interrupt an active run or approve a task after checking its result.', """
<h2>Set up human review</h2>
<p>Under <strong>Codex → My Codex defaults</strong>, clear <strong>Allow eligible tasks to close without my review</strong> and save. Put an explicit acceptance test in the task before assigning it. For example, request a launch plan with a named owner, a measurable stop condition and a rollback step.</p>
<h2>Follow an assignment</h2>
<p>Open <strong>Dawn → Conversations &amp; assignments</strong> and select the run for your task. Check the task title, assignee and time. Choose <strong>Open task</strong> to compare the work with its requirements.</p>
<ul><li><strong>Queued</strong> · The worker has yet to start. For a long wait, check <a href="/docs/assignment-errors/">assignment troubleshooting</a>.</li><li><strong>Running</strong> · Watch progress. Use available guidance controls to clarify the expected result. Use Interrupt run or Cancel to stop work you no longer want.</li><li><strong>Waiting for you</strong> · Answer the specific question in the run. Supply a decision or a non-sensitive fact. Never give the agent a device code or password.</li></ul>
<h2>Decide whether it is done</h2>
<p>Read the result. For the launch example, a plan saying “roll back if needed” still lacks a measurable condition. Request the missing detail in a follow-up. When the result satisfies the task and the run is in review, select <strong>Approve</strong>. Check the resulting status on the board.</p>
<p>Task approval cannot apply a local file proposal. Review <a href="/docs/project-files/">file changes</a> separately. If a run ends as uncertain, inspect the task and activity first to avoid repeating work.</p>""")

article('studio', 'Work locally in Dayguild Studio', 'Start a separate Codex terminal, select a trusted project and resume a previous conversation.',r"""
<h2>Open an interactive terminal</h2>
<p>Run the command below from an interactive terminal, or use <strong>Open Dayguild Studio</strong> inside the extracted download. Studio uses the bundled Codex App Server and a separate private profile. It does not process Dayguild assignments. Model calls and enabled integrations can send data to their own providers.</p>
:::Terminal or PowerShell
@CLI@ studio
:::
<h2>Sign in and choose a project</h2>
<ol><li>Enter <code>login</code>. Read the request, then type <code>confirm</code> followed by a space and the displayed confirmation code. On OpenAI’s device page use the separate device code. Keep both private.</li><li>Enter <code>account</code> to check access, then <code>models</code>. Choose <code>model</code> followed by an available ID and <code>effort</code> followed by a supported level.</li><li>For read-only access enter <code>project /absolute/path/to/repo</code> or <code>project C:\Projects\My App</code> on Windows. Confirm the directory. Use <code>project-write</code> only when intentionally granting edits to a trusted project.</li></ol>
<h2>Run and return</h2>
<p>Enter <code>new</code>, confirm and try <code>send Summarize the project layout</code>. Inspect each proposed action before confirming. <code>cancel</code> discards a staged action. <code>interrupt</code> asks to stop an active turn. <code>quit</code> ends the session.</p>
<p>To return, open Studio, select the same project, enter <code>threads</code> and use <code>resume</code> followed by the thread ID. Enter <code>history</code> for recent turns and <code>status</code> for the current project and settings.</p>
<h2>Inspect or sign out</h2>
<p>Use <code>palette</code> to find methods, <code>mcp</code> for tool server status and <code>limits</code> to inspect account limits. To remove the Studio sign-in, type <code>logout</code> and confirm before quitting. See the <a href="https://github.com/cogniloom/dayguild/tree/main/internal/studio">full Studio reference</a> and <a href="/docs/uninstall/">profile removal instructions</a>.</p>""")


article('install-errors', 'Fix installation and startup errors', 'Recover a missing command, a failed checksum, a blocked application or a missing Codex engine.', r"""
<h2>Command not found or not recognized</h2>
<p>If you extracted an archive, launch from the extracted directory using the <a href="/docs/commands/">full executable name</a>. Only the scripts install the short command. On Windows open a new PowerShell window after installation. On macOS or Linux try <code>"$HOME/.local/bin/@CLI@" resume</code>. If that works, <a href="/docs/configure/">check PATH and command order</a>.</p>
<p>“Another command already exists” means the installer protected an existing file. Check its location and owner. Use a manual download in a separate folder if the other program is still needed. Do not remove an unknown command.</p>
<h2>Checksum failed or incomplete bundle</h2>
<p>Stop. Keep the existing installation. Download the installer again in an empty directory, or download a new matching archive and checksum together. <a href="/docs/verify-download/">Verify the digest</a>. Check for a truncated download, a renamed file or a network sign-in page saved as an archive. If a fresh download still differs, report the filename and time to support before opening it.</p>
<h2>Windows or macOS refuses to open it</h2>
<p>Verify the operating system and processor match the <a href="/docs/install/">download</a>. The Windows and Apple silicon previews are unsigned. Leave security protections enabled. If PowerShell scripts are restricted, use the ZIP only where permitted. If the application itself is blocked, ask your administrator about approved alternatives.</p>
<h2>Codex is missing or damaged</h2>
<p>Close the app and extract the entire verified archive into a fresh local folder. On Windows check for <code>engine\bin\codex.exe</code>. On Linux keep <code>codex</code> beside <code>dayguild-worker</code>. On macOS keep the app bundle intact. Reopen from the new location and <a href="/docs/autostart/">update startup</a> if needed.</p>
<h2>Linux launcher does nothing</h2>
<p>Open a terminal in the extracted folder. Run <code>./dayguild-worker resume</code> after pairing or <code>./dayguild-worker --headless</code> on first use. Check for an unsupported CPU, a drive that prevents execution, or a missing graphical session. Use a local user-owned folder where programs are allowed. <a href="/docs/headless/">Pair from another browser</a> if there is no desktop.</p>""")

article('connection-errors', 'Fix pairing and offline runners', 'Diagnose a missing link, expired code, disconnected account or a runner that stays offline.', """
<h2>No pairing link appeared</h2>
<p>Opening a paired copy resumes work silently. First check <strong>Codex → Check connection</strong>. If already paired to the right account, keep it. If this is a fresh setup, run <code>@CLI@ connect @APP@ --headless</code> to print the link. Open it on a trusted device while the terminal stays open.</p>
<h2>Code expired or does not match</h2>
<p>Cancel the pending request. Close old pairing tabs, check your signed-in account and Guild and start one new <a href="/docs/pair/">pairing request</a>. Dayguild links expire after ten minutes. Do not approve mismatching digits. An unexpected request should be declined.</p>
<h2>“No current pairing” after a restart</h2>
<p>Check which copy <a href="/docs/configure/">your terminal finds</a>. Use the original local user and the same release channel. A different user, fresh Docker volume or different build can have a separate private folder. If the old machine is gone, unpair it from Dayguild before starting a replacement.</p>
<h2>Paired but disconnected</h2>
<p>Pairing identifies your computer. The OpenAI sign-in expires separately. Return to Codex, request a fresh ChatGPT sign-in and use the new device code at OpenAI. If unavailable, check your account’s device sign-in settings or organization policy. For a wrong account, select Disconnect while the worker is online, wait for the change and sign in again.</p>
<h2>Online yesterday, offline today</h2>
<ol><li>Wake the paired computer. Check network connectivity and the <a href="/docs/autostart/">startup entry</a>. If needed, stop the supervised worker and use <code>@CLI@ resume</code> in a terminal.</li><li>Look for “Dayguild Connect is running.” Allow time for a retry after a network interruption. The worker uses outbound HTTPS long polling. A proxy that closes quiet connections too quickly can interrupt the wait.</li><li>Check connection again in Dayguild. If the credential was revoked, start a new pairing. If only assignments are waiting, check <a href="/docs/assignment-errors/">the job state</a> before retrying.</li></ol>""")

article('assignment-errors', 'Fix stuck assignments', 'Follow a task from assignment to review and decide whether it is safe to retry.', """
<h2>There is no run</h2>
<p>Open the saved task and confirm it is assigned to the intended agent in the correct Guild. A newly imported task starts unassigned. Under <strong>Codex</strong>, check that the correct account is connected and that <strong>Allow background work on assignments</strong> is enabled and saved. Creating a profile alone does not start work.</p>
<p>Open Dawn’s assignment history and check whether an earlier run already exists. If needed, make a small test task with a distinct title and one clear deliverable. Leave automatic closing disabled so you can inspect the result.</p>
<h2>Queued or waiting</h2>
<p>Each personal worker handles one claim at a time. Look for an earlier run still in progress or awaiting an answer. If the worker shows Offline, <a href="/docs/connection-errors/">restore the connection</a>. For <strong>Waiting for you</strong>, answer the question inside that run. Reassigning can create additional work.</p>
<h2>Blocked or failed</h2>
<p>Read the last event and open the task. Supply missing information. Check that the selected model and reasoning level are still <a href="/docs/models/">available</a> and that the connected account has usage remaining. For a local file proposal, review the indicated file on the runner. For long work that timed out, split the task into smaller verifiable steps.</p>
<h2>Cancelled or uncertain</h2>
<p>Check activity, comments, outputs and the task status first. A lost connection can leave the outcome unclear. An interruption may still have consumed provider usage. If work is missing and it is safe to repeat, use <strong>Run settings &amp; retry → Retry</strong> once and watch the new run.</p>
<h2>Finished but still open</h2>
<p>If the run says Review, read the result, check the acceptance criteria and <a href="/docs/review/">approve it</a> when ready. Check required fields, permissions and allowed workflow transitions if the board status is unchanged.</p>""")

article('notification-errors', 'Restore missing notifications', 'Check the inbox first, then isolate email, browser permission and phone delivery issues.', """
<h2>Find the event</h2>
<p>Open Notifications in the expected Guild. Ask a teammate to create one relevant test update on a task you follow. Note the time. If nothing appears in the inbox, confirm the account, membership, task access and notification preferences. A disabled device permission alone does not explain an empty inbox.</p>
<h2>Inbox works but email is missing</h2>
<p>Open <strong>Notifications → Delivery</strong> and save <strong>Email updates</strong>. Verify which address is associated with your account. Check junk, filters and organization quarantine. Avoid requesting repeated emails. If the issue persists, report the time and type of event without forwarding private content.</p>
<h2>Push is missing on one device</h2>
<ol><li>Open the installed <a href="/docs/mobile/">web app</a> on the affected device. On iPhone or iPad, launch from the Home Screen icon.</li><li>Verify notification permission for both the site and the app or browser in system settings. A previously denied prompt may need to be reset there.</li><li>In Dayguild choose <strong>Enable on this device</strong> when available. Repeat after changing browsers, reinstalling or clearing site data.</li><li>Check Focus, Do Not Disturb, battery restrictions and scheduled notification summaries. Test a new event while the app is in the background.</li></ol>
<p>A generic activity alert is intentional. Open Dayguild to view the private details. If device delivery is unavailable, use the <a href="/docs/notifications/">inbox or email</a>.</p>""")

article('access-errors', 'Recover account or Guild access', 'Handle an expired sign-in email, a missing invitation, a passkey prompt or the wrong workspace.', """
<h2>The sign-in email did not arrive</h2>
<p>Check the spelling of your address and search your inbox and spam folder for Dayguild. Check whether a company mail filter delayed delivery. If a link has expired, return to <a href="@APP@/guild/login?mode=login">Dayguild sign-in</a> and request a new link. Use the newest message in a trusted browser. Keep sign-in links private.</p>
<h2>My passkey or authenticator fails</h2>
<p>Use the device and profile that hold the passkey. For a time-based code enable automatic time on the phone and enter one fresh code before it changes. Try another enrolled sign-in option if offered. Keep an existing signed-in session open while you review <strong>Your guild → Account security</strong>. Confirm a replacement works before removing an old method.</p>
<h2>I see an empty Guild</h2>
<p>Check the signed-in email. Choose <strong>Switch guilds</strong> and look for the expected name. If the invitation went to a different address, contact the owner. Invitations expire after 48 hours. Ask the owner to check membership and available guest slots before reissuing one.</p>
<h2>I need help from the operator</h2>
<p>Use the <a href="/imprint/">support contact</a>. Include your device type, approximate time, time zone and the error wording. Remove codes, account identifiers, private links and project data from screenshots. Support does not need your password, passkey, authenticator seed or browser cookies.</p>""")


article('local-board', 'Run the project board locally', 'Start a single private workspace on localhost with Docker Compose and inspect the first login.',r"""
<h2>Choose the right installation</h2>
<p>The local quickstart provides one project board with an administrator and encrypted databases. It leaves hosted identity, multiple Guilds, Dawn, automatic assignments and external mail disabled. To use your own Codex account with the hosted service, <a href="/docs/install/">install Connect</a>. A server for multiple Guilds requires a separate <a href="/docs/hosted-guild/">gateway and identity service</a>.</p>
<h2>Start the board</h2>
<p>On Linux, macOS or WSL, install Git, Bash and Docker with Compose v2 supporting <code>up --wait</code>. Run the following in a private working directory. Allow time for the initial image downloads and build.</p>
:::Bash
git clone https://github.com/cogniloom/dayguild.git
cd dayguild
bash scripts/up.sh
docker compose ps
:::
<p>When the app is healthy, open <code>http://localhost:7080</code> on this machine. Use this exact origin. Sign in as <code>admin@localhost.test</code> with the initial password on the <code>STRATA_ADMIN_PASSWORD</code> line of the newly generated <code>.env</code>. Read it locally and keep the file private. Changing this value later will not reset the existing account.</p>
<h2>Verify persistence</h2>
<p>Create a test item and refresh the page. Stop the stack from the repository root, then restart it and check that the item remains.</p>
:::Bash
docker compose down
bash scripts/up.sh
:::
<p>The named volume survives a normal shutdown. Preserve it and the original <code>.env</code>. Removing the volume destroys the workspace. Review <a href="/docs/backup/">backup and recovery</a> before changing the deployment.</p>
<h2>If startup fails</h2>
<p>Run <code>docker compose ps</code> and inspect <code>docker compose logs app</code> privately. Check Docker is running, port 7080 is free and the original configuration is present. If an encryption key is missing, recover the original. Do not initialize a blank workspace over existing data or publish the local HTTP port on the internet.</p>""")

article('backup', 'Back up and restore a local board', 'Protect your data volume and encryption keys together, and test recovery away from the original workspace.', r"""
<h2>Identify what you need</h2>
<p>This guide covers the <a href="/docs/local-board/">local Compose board</a>. For a hosted account, export filtered work from a project or contact the service operator. A task export cannot restore an entire workspace.</p>
<p>The named volume holds the databases and supporting files. The private <code>.env</code> holds <code>STRATA_DB_KEY</code> for strata.db, <code>STRATA_GITHUB_DB_KEY</code> for github.db and <code>STRATA_INTEGRATION_KEY</code> for integration credentials. These are three different 64-character hexadecimal values. You need the originals even after a reinstall.</p>
<h2>Take a consistent copy</h2>
<ol><li>Record your source revision with <code>git rev-parse HEAD</code>. Keep a protected copy of the full configuration in a separate secure store. Check that the copy is readable without printing secrets into logs.</li><li>Ask users to finish edits. From the repository directory, identify the volume and stop the app.</li></ol>
:::Bash
docker compose volumes
docker compose stop app
docker compose ps --all
:::
<p>Confirm the app is stopped. Use the volume backup feature of your Docker environment or storage provider to capture the complete volume with ownership and permissions. Protect the backup, record its date and matching configuration version, and start the original service again.</p>
:::Bash
docker compose start app
docker compose ps
:::
<h2>Rehearse recovery</h2>
<ol><li>Use an isolated machine with a separate empty volume and the same source revision. Keep the original deployment and backup intact.</li><li>Restore the complete volume to the destination used by Compose. Restore the matching protected <code>.env</code> in the checkout before the first start. Limit file access to the owner.</li><li>Run <code>bash scripts/up.sh</code>. Sign in with an existing account and compare known tasks, dates and attachments with your recovery checklist. Record the outcome and recovery time.</li></ol>
<p>On a key or database error, stop the test. Verify the configuration and volume belong to the same deployment. New keys cannot recover existing data. The local quickstart does not convert plaintext volumes or support the built-in SQLite backup commands in encrypted mode.</p>""")

article('hosted-guild', 'Configure a multi-Guild server', 'Plan a separate Accounts deployment, set server options and verify the installation before inviting members.', """
<h2>Prepare the services</h2>
<p>This guide is for operators building from source. To manage a Guild at Dayguild, start with <a href="/docs/members/">members and account security</a>. The public repository includes the gateway and an <a href="https://github.com/cogniloom/dayguild/tree/main/accounts">Accounts protocol adapter</a>. You supply the identity directory, sign-in and recovery pages, email delivery and any other external services.</p>
<h2>Set the environment for the app</h2>
<dl>
<dt><code>DAYGUILD_ORIGIN</code></dt><dd>Canonical public HTTPS app origin, for example <code>https://app.example.org</code>. Enables the Guild gateway.</dd>
<dt><code>DAYGUILD_ACCOUNTS_ORIGIN</code></dt><dd>Separate HTTPS sign-in origin, for example <code>https://accounts.example.org</code>. Register the matching callbacks in your identity service.</dd>
<dt><code>DAYGUILD_MASTER_KEY_FILE</code></dt><dd>Mount a read-only file containing one random 32-byte key encoded as 64 hexadecimal characters. Store a separate protected backup and preserve it across restarts.</dd>
<dt><code>STRATA_DATA_DIR</code></dt><dd>Mount private persistent storage writable by the service account. The application image defaults to <code>/data</code>.</dd>
<dt><code>DAYGUILD_MAX_OPEN</code></dt><dd>Maximum concurrently open Guild stores. The default is 24. Check memory and file descriptor usage before increasing it.</dd>
<dt><code>DAYGUILD_BETA_PORTFOLIOS</code>, <code>DAYGUILD_BETA_PROJECTS</code>, <code>DAYGUILD_BETA_GUESTS</code></dt><dd>Defaults of 1 portfolio, 5 projects and 3 guests per Guild.</dd>
</dl>
<h2>Configure the edge</h2>
<p>Use a TLS proxy that supports long polling. Set <code>DAYGUILD_TRUSTED_PROXY</code> only for the CIDR of a trusted proxy that replaces client address headers. Exclude credentials, bodies and OAuth query strings from logs. Use distinct origins, volumes, keys and runner profiles in each environment.</p>
<p>Leave <code>REMBERO_ORIGIN</code> empty until the provider registers your issuer and exact callback. Hosted API workers and private push relays need their own credentials. See <a href="https://github.com/cogniloom/dayguild/blob/main/docs/hosting.md">server settings and optional services</a>.</p>
<h2>Verify before rollout</h2>
<p>Create two test identities in different Guilds. Check sign-in, project visibility, invitation acceptance, logout and worker revocation. Restart the app and confirm the same projects load. Test recovery on an isolated copy. Supply your own operator notices, support contact and retention policy before accepting user data.</p>""")

article('docker-runner', 'Run Connect in Docker', 'Build a personal headless worker with persistent state on a machine only you control.', r"""
<h2>Prepare the host</h2>
<p>Use a private Docker host that only you administer. Container logs can show a pairing URL and local code. Do not use shared CI machines or a multi-user host. The public source build targets the live Dayguild app. A runner uses your own account. It is separate from the <a href="/docs/local-board/">local board</a>.</p>
<h2>Build the worker</h2>
<p>Clone <a href="https://github.com/cogniloom/dayguild">the source repository</a> and open its root directory. Use a reviewed revision.</p>
:::Bash
docker build --target worker -f cmd/dayguild-worker/Dockerfile -t dayguild-connect:local .
:::
<p>Start the first container in the foreground. The named volume preserves the pairing across restarts. Keep it private.</p>
:::Bash
docker run --name dayguild-connect --init --read-only --cap-drop ALL \
  --security-opt no-new-privileges --pids-limit 128 --cpus 1 --memory 1g \
  --tmpfs /tmp:rw,nosuid,nodev,size=128m,mode=1777 \
  --mount type=volume,source=dayguild-connect-private,target=/state \
  -e HOME=/state -e DAYGUILD_HEADLESS=1 dayguild-connect:local
:::
<h2>Authorize and restart</h2>
<p>Open the printed URL in a trusted browser, check the eight digits and <a href="/docs/pair/">finish both authorizations</a>. Check the runner under Codex. Avoid restart loops while waiting to pair. When work is idle, stop the worker from a second terminal.</p>
:::Bash
docker stop dayguild-connect
:::
<p>Restart the same container with its original volume. Keep the attached session open while you verify it is online.</p>
:::Bash
docker start -a dayguild-connect
:::
<h2>Retire the container</h2>
<p>While the worker can still connect, disconnect and unpair in Dayguild. Stop it and remove the named container in Docker. Removing a container leaves the named volume behind. Only remove <code>dayguild-connect-private</code> after confirming that its state and local proposals are no longer needed.</p>""")

SECTIONS = [
    ('start-here', 'Getting started', ('start', 'projects', 'members', 'mobile')),
    ('install-connect', 'Install and pair Connect', ('install', 'install-windows', 'install-mac', 'install-linux', 'verify-download', 'pair', 'headless', 'docker-runner')),
    ('settings', 'Configure and manage Connect', ('configure', 'commands', 'autostart', 'project-files', 'update', 'uninstall')),
    ('dawn', 'Dawn, Codex and your agents', ('connect', 'models', 'agents', 'review', 'studio', 'memory', 'notifications')),
    ('fix', 'Troubleshooting', ('troubleshooting', 'install-errors', 'connection-errors', 'assignment-errors', 'access-errors', 'notification-errors')),
    ('servers', 'Self-hosting', ('local-board', 'backup', 'hosted-guild')),
]
