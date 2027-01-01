// Sends the emails of a TagProof server from a Gmail account, for hosts that close the mail ports. Free: 100 recipients a day.
//
// Use a Google account made for this and nothing else.
// 1. script.google.com, New project, paste this file over what is there, save.
// 2. Project Settings, Script Properties: add SECRET with 32 or more random characters.
// 3. Choose the function "allow" and press Run. Google asks for the permission to send email as you.
// 4. Deploy, New deployment, Web app. Execute as: Me. Who has access: Anyone. (The secret keeps others out.)
// 5. On the server: TAGPROOF_MAIL_URL = the address that ends in /exec, TAGPROOF_MAIL_SECRET = the same secret.
// After a change of this file: Deploy, Manage deployments, Edit, New version. The address stays the same.

function doPost(e) {
  const say = (text) => ContentService.createTextOutput(text);
  try {
    const secret = PropertiesService.getScriptProperties().getProperty('SECRET');
    const m = JSON.parse(e.postData.contents);
    if (!secret || secret.length < 16 || m.secret !== secret) return say('error: the secret is not the one of this script');
    const sent = CacheService.getScriptCache(); // the server tries again when an answer got lost
    if (sent.get(m.id)) return say('ok');
    MailApp.sendEmail({ to: m.to, subject: m.subject, body: m.text, htmlBody: m.html, name: 'TagProof' });
    try { sent.put(m.id, '1', 21600); } catch (_) {} // it is sent, whatever the cache says
    return say('ok');
  } catch (err) {
    return say('error: ' + err.message);
  }
}

function allow() {
  console.log(MailApp.getRemainingDailyQuota() + ' recipients left today');
}
