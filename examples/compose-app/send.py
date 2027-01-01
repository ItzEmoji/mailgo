"""Sends one email, as your application would."""

import os
import smtplib
from email.message import EmailMessage

username = os.environ.get("MAIL_USERNAME")

message = EmailMessage()
message["From"] = "app@example.com"
message["To"] = username or "customer@example.com"
message["Subject"] = "Hello from Compose"
message.set_content("It works.")

with smtplib.SMTP(os.environ["SMTP_HOST"], int(os.environ["SMTP_PORT"])) as smtp:
    if username:
        smtp.login(username, os.environ["MAIL_PASSWORD"])
    smtp.send_message(message)

print("Sent an email to", message["To"])
