# Changelog

## 0.1.0 (2027-01-02)


### Features

* add healthcheck command ([8118278](https://github.com/ItzEmoji/mailgo/commit/811827819660b0d4ce9e12b3ea938c953b8a0f41))
* **admin:** manage users, mailboxes and the catch-all store ([9137571](https://github.com/ItzEmoji/mailgo/commit/91375713f8fdab5fb1e8fe6349c46819fc5db929))
* **admin:** manage users, mailboxes and the catch-all store ([d980498](https://github.com/ItzEmoji/mailgo/commit/d980498e89129de8d1c29189fd746263b1995ef7))
* apply the TZ variable on all platforms ([1c68cfe](https://github.com/ItzEmoji/mailgo/commit/1c68cfea3f8f2600fc470dc773d1c451c7c436e7))
* **auth:** add users, initial setup and sign-in ([481c92c](https://github.com/ItzEmoji/mailgo/commit/481c92cdc1df13753c3d294e2d25ef94665c4414))
* **auth:** add users, sessions and roles ([0050dbd](https://github.com/ItzEmoji/mailgo/commit/0050dbd7693821d1b5fee011b3ea0bde94e36203))
* **cli:** add serve and reset-admin-password commands ([7d86a37](https://github.com/ItzEmoji/mailgo/commit/7d86a37647d308ed7a293718bbf2da1ebfbf1f2b))
* **cli:** add version command ([850bb81](https://github.com/ItzEmoji/mailgo/commit/850bb81718e471d53f87bf7549677a96db970d29))
* **config:** load settings from flags, environment and file ([814f454](https://github.com/ItzEmoji/mailgo/commit/814f454c65856f5d81c0ea786eaaa10e1bc09d0e))
* **imap:** serve mailboxes to mail clients ([67de81c](https://github.com/ItzEmoji/mailgo/commit/67de81cb1ffd6b834fec90b44a33da85fac452bc))
* **imap:** serve mailboxes to mail clients ([89de97d](https://github.com/ItzEmoji/mailgo/commit/89de97dc14c72982a6dee850f16652a46db9a8bd))
* **message:** parse mime messages for display ([12a4357](https://github.com/ItzEmoji/mailgo/commit/12a4357f2f31440090707cbf41a5f6561404e3e0))
* show the version after go install ([63671d6](https://github.com/ItzEmoji/mailgo/commit/63671d6f4fad159c7e68a24a7e78ab3551608737))
* **smtp:** receive and store messages ([cb9468c](https://github.com/ItzEmoji/mailgo/commit/cb9468c03e38c4db11e448b70ce20c1628fe1ff1))
* **smtp:** receive and store messages for local mailboxes ([adffc9b](https://github.com/ItzEmoji/mailgo/commit/adffc9b7691c051d6a8607ac18d19d7bb8cf2df6))
* **store:** add configuration and database ([b448ff4](https://github.com/ItzEmoji/mailgo/commit/b448ff428b136fd9a00356d4fe4792278e7ad0d8))
* **store:** add mailboxes and app passwords ([de16f66](https://github.com/ItzEmoji/mailgo/commit/de16f66ce7d616cb1438796c20e727d2159cf655))
* **store:** add sqlite database with migrations ([c7b1122](https://github.com/ItzEmoji/mailgo/commit/c7b1122ffabbbc99d781c7326fd4127529df4107))
* **web:** add about page with author, version and build number ([c27fb43](https://github.com/ItzEmoji/mailgo/commit/c27fb43225f04e61ddf99c22e60c7dd12b9602f2))
* **web:** add about page with author, version and build number ([8a00017](https://github.com/ItzEmoji/mailgo/commit/8a00017d720888c8aaeb60a19498915107ee8c41))
* **web:** add initial setup, sign-in and account pages ([002fbd3](https://github.com/ItzEmoji/mailgo/commit/002fbd3aa13bc1e9088c87b7553f6023d06c2a65))
* **web:** add mailboxes and app passwords ([91b014e](https://github.com/ItzEmoji/mailgo/commit/91b014ef6677d4f529874933799b08fce08ed7eb))
* **web:** introduce mailboxes and show their connection settings ([55df8c1](https://github.com/ItzEmoji/mailgo/commit/55df8c1df340ab94ff62051125cba738995921b6))
* **web:** introduce mailboxes and show their connection settings ([0b4c97a](https://github.com/ItzEmoji/mailgo/commit/0b4c97a0048d952338689b62dc7fe473bea62b60))
* **web:** manage mailboxes and app passwords ([223b668](https://github.com/ItzEmoji/mailgo/commit/223b6687c5217aafb28e067aad744abbcdb4a96a))
* **web:** show, search and manage messages ([88b46e9](https://github.com/ItzEmoji/mailgo/commit/88b46e988a0b7d385265665d497324aa3e514e65))
* **web:** show, search and manage messages ([374c04e](https://github.com/ItzEmoji/mailgo/commit/374c04e5b54bf0aef7e483d4dcecf50ab12019ee))


### Bug Fixes

* **admin:** show the absolute data directory and keep sizes on one line ([2e482c4](https://github.com/ItzEmoji/mailgo/commit/2e482c4513c148acf0a1c08442d49ec1109bad9e))
* end health check connections properly ([f54413e](https://github.com/ItzEmoji/mailgo/commit/f54413e88803bb352cbf926ef9bf222600b2aa32))
* start the compose example with podman ([7789bb0](https://github.com/ItzEmoji/mailgo/commit/7789bb0cf4ff0ebba1638c0b28bbe9012799e268))
* **store:** work without a temporary directory and explain a read-only one ([6449b80](https://github.com/ItzEmoji/mailgo/commit/6449b809fac7a5e4511e5c65086fde5b29ac651d))
* **web:** draw the attachment icon as svg ([1d7968d](https://github.com/ItzEmoji/mailgo/commit/1d7968d43c375499c78be49a09de463a2159e3c5))
