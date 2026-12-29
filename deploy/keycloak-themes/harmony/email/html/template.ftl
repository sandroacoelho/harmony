<#macro emailLayout>
<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <meta name="color-scheme" content="light only" />
  <title>Harmony</title>
  <style>
    /* Scoped, progressive enhancement — clients that strip <style> still get
       the inline styles below. Web-safe fonts only; mail clients won't load
       Space Grotesk. */
    body { margin: 0; padding: 0; background: #f4f4f1; }
    a { color: #86690f; }
    .hm-card a { color: #86690f; font-weight: 600; }
    @media (max-width: 480px) {
      .hm-card { padding: 24px 20px !important; }
    }
  </style>
</head>
<body style="margin:0; padding:0; background:#f4f4f1; -webkit-text-size-adjust:100%;">
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#f4f4f1;">
    <tr>
      <td align="center" style="padding:32px 16px;">
        <table role="presentation" width="440" cellpadding="0" cellspacing="0" border="0" style="width:440px; max-width:100%;">

          <!-- Brand -->
          <tr>
            <td align="center" style="padding:0 0 20px;">
              <table role="presentation" cellpadding="0" cellspacing="0" border="0">
                <tr>
                  <td style="width:26px; height:26px; background:#c9a227; border-radius:7px;">&nbsp;</td>
                  <td style="padding-left:11px; font-family:'Segoe UI',Helvetica,Arial,sans-serif; font-size:23px; font-weight:700; letter-spacing:-0.01em; color:#1b1a15;">Harmony</td>
                </tr>
              </table>
            </td>
          </tr>

          <!-- Card -->
          <tr>
            <td class="hm-card" style="background:#ffffff; border:1px solid #e7e5dd; border-top:3px solid #c9a227; border-radius:16px; padding:30px 32px; font-family:'Segoe UI',Helvetica,Arial,sans-serif; font-size:15px; line-height:1.6; color:#1b1a15;">
              <#nested>
            </td>
          </tr>

          <!-- Footer -->
          <tr>
            <td align="center" style="padding:18px 8px 0; font-family:'Segoe UI',Helvetica,Arial,sans-serif; font-size:12px; line-height:1.5; color:#8e8b7d;">
              Harmony &middot; task orchestration for your dev team<br />
              You received this because of activity on your Harmony account.
            </td>
          </tr>

        </table>
      </td>
    </tr>
  </table>
</body>
</html>
</#macro>
