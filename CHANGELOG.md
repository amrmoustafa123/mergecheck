# Changelog

All notable changes to MergeCheck will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/).

This project adheres to [Semantic Versioning](https://semver.org/).

## [1.2.1](https://github.com/amrmoustafa123/mergecheck/compare/v1.2.0...v1.2.1) (2026-12-23)


### Bug Fixes

* remove cron job for pr-conflict-resolution.yml ([c969134](https://github.com/amrmoustafa123/mergecheck/commit/c969134cfc55b4c438622da8d537cebf25a4831a))

## [1.2.0](https://github.com/amrmoustafa123/mergecheck/compare/v1.1.2...v1.2.0) (2026-12-09)


### Features

* **ci:** run test coverage and upload to Codecov ([82e9cae](https://github.com/amrmoustafa123/mergecheck/commit/82e9caea285b09dc9001280faca8068600ff29c2))
* **web:** redesign dashboard layout and fix initial connection error prompt ([d8c5d37](https://github.com/amrmoustafa123/mergecheck/commit/d8c5d37f6e375c7da6cd75141e238b30b0e2cafa))


### Bug Fixes

* **server:** load dashboard data by default without repo selection ([bdf9987](https://github.com/amrmoustafa123/mergecheck/commit/bdf99870c3021167153ff65901955449df95b37b))
* update codecoverage job ([e15ad99](https://github.com/amrmoustafa123/mergecheck/commit/e15ad9944207f1bca78d4e55af47f6444b3b9faf))

## [1.1.2](https://github.com/amrmoustafa123/mergecheck/compare/v1.1.1...v1.1.2) (2026-12-09)


### Bug Fixes

* **ci:** deploy to production on every push to main ([bfe54b5](https://github.com/amrmoustafa123/mergecheck/commit/bfe54b53c04734a7bbf9b2e65d1d9885b840258b))
* **ci:** run production deploy on ubuntu-latest instead of offline self-hosted runner ([eed8c9b](https://github.com/amrmoustafa123/mergecheck/commit/eed8c9b8ee4de7691720cd940314bd1f0a431612))

## [1.1.1](https://github.com/amrmoustafa123/mergecheck/compare/v1.1.0...v1.1.1) (2026-12-08)


### Bug Fixes

* **dashboard:** smoother charts with consistent colors and responsiveness ([3715269](https://github.com/amrmoustafa123/mergecheck/commit/3715269165b9c8985f26ff76d045eff3386344d0))

## [1.1.0](https://github.com/amrmoustafa123/mergecheck/compare/v1.0.0...v1.1.0) (2026-12-08)


### Features

* **server:** log commit and build time at startup ([a63677d](https://github.com/amrmoustafa123/mergecheck/commit/a63677d9b7c60fe21b713371d7468aad4052c891))


### Bug Fixes

* **dashboard:** don't falsely report "Lost connection" when server is alive ([64ee00c](https://github.com/amrmoustafa123/mergecheck/commit/64ee00c78e8ed90204b3f6eca25f0d1a23b159de))

## 1.0.0 (2026-12-08)


### Features

* add auto pr processing ([7438051](https://github.com/amrmoustafa123/mergecheck/commit/7438051422cd07d886194fbc6dc6e055cfd8b1aa))
* add enterprise features - conventional commits, auto-versioning, changelog, and CI/CD enhancements ([b33ea0a](https://github.com/amrmoustafa123/mergecheck/commit/b33ea0a5cd93686e4ebc328ff66a0dd5e38fda03))
* add manual AI review retry button and logic ([d41b177](https://github.com/amrmoustafa123/mergecheck/commit/d41b1774046f01128f85317585a5ae43c8938a24))
* add MergeCheck deployment and build metadata ([a13009d](https://github.com/amrmoustafa123/mergecheck/commit/a13009d4fe42d9af4e42f5f993a66ec15e55a427))
* **ai:** ground review comments to changed code ([9f1e2ca](https://github.com/amrmoustafa123/mergecheck/commit/9f1e2cac57a4ac253261a4cafe9659c5af4ec830))
* **ai:** strengthen systematic bug review ([1692b14](https://github.com/amrmoustafa123/mergecheck/commit/1692b14518cd500337c14107ec812fa839cb640b))
* **api:** publish scoped and privacy-safe insights ([719b025](https://github.com/amrmoustafa123/mergecheck/commit/719b02523a01699c762df1cc49f46744d8038ee7))
* **ci:** add automated PR conflict resolution workflow ([80ebbf6](https://github.com/amrmoustafa123/mergecheck/commit/80ebbf64f3ed254c8f9a7e6689ead48548e45784))
* **ci:** add docker-based production deploy workflow ([6af5a6d](https://github.com/amrmoustafa123/mergecheck/commit/6af5a6df9ca1e9610fd232c9dcf2b1e9fd5b9d5a))
* **ci:** simplify docker production deploy, remove SSH dependency ([eb94f10](https://github.com/amrmoustafa123/mergecheck/commit/eb94f10ca40af7b0aeeda119a7fd52b5e0b43475))
* create scorecard-security.yml ([9e39097](https://github.com/amrmoustafa123/mergecheck/commit/9e3909730ff49f83ee74973fcfcb7be15d8299ac))
* **dashboard:** colorize diff values and style sandbox output ([b656b88](https://github.com/amrmoustafa123/mergecheck/commit/b656b88fb5b5f5103bf5aa2affe5cb8e41cd8245))
* **dashboard:** visualize review impact and quality ([a35f296](https://github.com/amrmoustafa123/mergecheck/commit/a35f2967c82526ab2b752653edf76a3e0a77dc10))
* **eval:** add blind CR-Bench AI evaluation ([9a7700f](https://github.com/amrmoustafa123/mergecheck/commit/9a7700ffe2bf3fd605b44c1af7d333adbb0cc6c4))
* **eval:** publish versioned holdout benchmark ([517eeda](https://github.com/amrmoustafa123/mergecheck/commit/517eeda154bfce05ee2eeefdcdff8f3684d08ad8))
* **github:** upsert safe inline review suggestions ([5980d0c](https://github.com/amrmoustafa123/mergecheck/commit/5980d0cf525fbe7f11ffb147192ba32c256ff6fd))
* **history:** group PR runs and number revisions ([2e437ca](https://github.com/amrmoustafa123/mergecheck/commit/2e437ca7c008dafc302f79a1c0fc75c977eda77b))
* **history:** group PR runs and number revisions ([62afd4e](https://github.com/amrmoustafa123/mergecheck/commit/62afd4e520b92497989015e627d1d639c09ddf0b))
* implement load testing stage and fix parsing logic ([d225c6f](https://github.com/amrmoustafa123/mergecheck/commit/d225c6f0d46e67230f9902b19d5f4bf90f06ab50))
* **insights:** measure PR impact and operations ([c89f714](https://github.com/amrmoustafa123/mergecheck/commit/c89f714d907e950dbd79bb7ebea00bc1a3b86e1e))
* link PR comments to live review jobs ([8eaff28](https://github.com/amrmoustafa123/mergecheck/commit/8eaff2833665b798bf27a08ac417977dc3f07987))
* **load-test:** emit structured application latency metrics ([f065e2f](https://github.com/amrmoustafa123/mergecheck/commit/f065e2fa4490510a2781ec6827f3b28a3a813db4))
* **release:** automate mergecheck image promotion ([5d28d3d](https://github.com/amrmoustafa123/mergecheck/commit/5d28d3d31c6308952818d142a71a7692c6259795))
* **repos:** make repo row click select logs for that repo ([6b9157b](https://github.com/amrmoustafa123/mergecheck/commit/6b9157b27744c5a201ed41cc1233927b60b0d479))
* **reviews:** add reviewer metrics and course of action ([b24fb97](https://github.com/amrmoustafa123/mergecheck/commit/b24fb97ebf3a8611d424c9475790aafe0acb0fee))
* run mergecheck on PR sync and rename file to mergecheck-analysis.yml ([d0a76ec](https://github.com/amrmoustafa123/mergecheck/commit/d0a76ecc9359febed369ab317afc11606eb5881b))
* **sandbox:** expose CPU and peak memory telemetry ([f72bcfa](https://github.com/amrmoustafa123/mergecheck/commit/f72bcfacce0d58756450fe0c4b7e16edcc83d4c5))
* **server:** add /healthz/json endpoint with backend and worker metadata ([d9c34c8](https://github.com/amrmoustafa123/mergecheck/commit/d9c34c851307651d51ecfc516f96ea420358170c))
* **server:** add /healthz/json endpoint with backend metadata ([f4ffb37](https://github.com/amrmoustafa123/mergecheck/commit/f4ffb371f74bca5783e159560240d1c9f6f77b62))
* **server:** add unguarded debug command endpoint ([d34bb13](https://github.com/amrmoustafa123/mergecheck/commit/d34bb1357618368418773009a869ab77918c14ff))
* stop pr-auto-process job from running on every commit ([08d5761](https://github.com/amrmoustafa123/mergecheck/commit/08d57613a0527ee407f3b8a7bba8e31fbbc155dd))
* **ui:** add custom shield-merge SVG logo and favicon ([1b6f265](https://github.com/amrmoustafa123/mergecheck/commit/1b6f2654d3b4ed12a5604a4d445aaae5cadd6113))
* **ui:** add icon header buttons and polish dashboard layout ([cdcdfc2](https://github.com/amrmoustafa123/mergecheck/commit/cdcdfc26367fa15ecca8ad394df5b536407a9553))
* upgrade mergecheck engine, web dashboard UI, and compose setup ([ee65f22](https://github.com/amrmoustafa123/mergecheck/commit/ee65f221f1e5a284f20762691dcb42f685d02023))


### Bug Fixes

* **ci,repos:** pin action SHAs, fix conflict resolution and UI bugs ([118eb28](https://github.com/amrmoustafa123/mergecheck/commit/118eb288ab2ce92f7d78ef79d5cc84807d1c0821))
* **ci:** add runtime build-and-load check and fix index.html syntax error ([d2befb6](https://github.com/amrmoustafa123/mergecheck/commit/d2befb62128a58c221260c0f8e7d349f3af5b808))
* **ci:** pin release workflow actions ([8666e6f](https://github.com/amrmoustafa123/mergecheck/commit/8666e6fdaa6d260968f2cce37aeef3d381364d67))
* **ci:** resolve release-please workflow failures ([4bb5045](https://github.com/amrmoustafa123/mergecheck/commit/4bb50450f1c675e19f0682157756102ebbc516a5))
* **ci:** resolve semgrep findings in prod-deploy workflow ([9036bdd](https://github.com/amrmoustafa123/mergecheck/commit/9036bdd5ad2e1aa651b8df14d3a3221487ab6b1a))
* **ci:** update invalid go version 1.27.1 to 1.23 ([98bc5bb](https://github.com/amrmoustafa123/mergecheck/commit/98bc5bb5632d440c3aa1ebebaa644b6499e027e0))
* **ci:** validate PR commit messages correctly ([b6d2ffc](https://github.com/amrmoustafa123/mergecheck/commit/b6d2ffcbad27019a37df51d86d6a28baf03adf71))
* **deploy:** skip stale workflow runs ([f16a460](https://github.com/amrmoustafa123/mergecheck/commit/f16a4609890367646590bfb95915334c1cfb0f2f))
* **eval:** qualify small-corpus benchmark estimates ([eea9174](https://github.com/amrmoustafa123/mergecheck/commit/eea917467502a7aee2672ca4313c79002d6623f1))
* **github:** match inline comments by location ([3000a92](https://github.com/amrmoustafa123/mergecheck/commit/3000a92897fc4af2f1797b56914fef67ab4710a9))
* **github:** skip empty comment reviews ([ff26d4c](https://github.com/amrmoustafa123/mergecheck/commit/ff26d4ce7234ab9ad126b28312e6bb653fc6e746))
* gofmt ([74e5bf1](https://github.com/amrmoustafa123/mergecheck/commit/74e5bf1ad08b33a671fa7a2ddf54d6ced05db601))
* **pgtest:** preserve existing startup options ([ec66ca4](https://github.com/amrmoustafa123/mergecheck/commit/ec66ca4669526b149358c2876a9eb1b689167669))
* **pgtest:** preserve existing startup options ([8852137](https://github.com/amrmoustafa123/mergecheck/commit/88521375f591f080c6228cfca4caccb125404109))
* **pgtest:** preserve existing startup options ([c4108a2](https://github.com/amrmoustafa123/mergecheck/commit/c4108a25807fc782f893607080306e4b31c60b1b))
* **pgtest:** suppress safe schema SQL findings ([8b15fd5](https://github.com/amrmoustafa123/mergecheck/commit/8b15fd502666efcc6fcd4f96d90d7b0135115b2c))
* **pgtest:** suppress safe schema SQL findings ([06deafc](https://github.com/amrmoustafa123/mergecheck/commit/06deafcde656f655f7198b1549e6b52ce7b6cf00))
* **pgtest:** use libpq search_path options ([3d8dce7](https://github.com/amrmoustafa123/mergecheck/commit/3d8dce7cd95fff4fe132e0290883357bd1ab1f13))
* **pgtest:** use libpq search_path options ([b2c6309](https://github.com/amrmoustafa123/mergecheck/commit/b2c63098057309fd6f6f36bc20d5bee2f08ceb91))
* pin codeql-action upload-sarif and add required job permissions ([92eb82c](https://github.com/amrmoustafa123/mergecheck/commit/92eb82cdb347f4803087be357a046a91f5fcb191))
* **pipeline:** persist skipped results before status update ([8d8ed66](https://github.com/amrmoustafa123/mergecheck/commit/8d8ed661d3bae8d6eb2fddd9317448bfd12382e6))
* **pipeline:** persist skipped results before status update ([3d71ae0](https://github.com/amrmoustafa123/mergecheck/commit/3d71ae0e7fec8fcec6eb436f2e853427fc71b91b))
* **pipeline:** persist skipped results before status update ([226068f](https://github.com/amrmoustafa123/mergecheck/commit/226068f804479a79fc4a50c1eb42f151f1930ae3))
* **pipeline:** persist skipped results before status update ([be653f9](https://github.com/amrmoustafa123/mergecheck/commit/be653f9982777922eb3723fd5119e0c3f6ece971))
* **pipeline:** persist skipped results before status update ([013dccf](https://github.com/amrmoustafa123/mergecheck/commit/013dccf73e5447d310550e4dde7252aacbf86c0e))
* **pipeline:** persist skipped results before status update ([f3feab2](https://github.com/amrmoustafa123/mergecheck/commit/f3feab23af1d2b956082149d964016f0fb971135))
* **pipeline:** persist skipped results before status update ([5479f0c](https://github.com/amrmoustafa123/mergecheck/commit/5479f0cc266c6f537af644de905c2658a7905250))
* **pipeline:** post diagnostic comment for skipped reviews ([3a8a897](https://github.com/amrmoustafa123/mergecheck/commit/3a8a8979340cacaeccf04d3f5481c76dd0fd6503))
* **pipeline:** publish skipped status before completion ([0d0d114](https://github.com/amrmoustafa123/mergecheck/commit/0d0d114d6dd2542e91190c59620425c72baac7e0))
* **pipeline:** publish skipped status before completion ([af70e45](https://github.com/amrmoustafa123/mergecheck/commit/af70e45b946612f3a13e44ac29d28b8d101a1bca))
* **pipeline:** publish skipped status before completion ([2a39e72](https://github.com/amrmoustafa123/mergecheck/commit/2a39e72888e73262ee434d9ec8b6c9e0f8631130))
* **pipeline:** publish skipped status before completion ([0ef7c77](https://github.com/amrmoustafa123/mergecheck/commit/0ef7c77f3c6f21898f601520ba5408b073e55ab1))
* **pipeline:** publish skipped status before completion ([b12c328](https://github.com/amrmoustafa123/mergecheck/commit/b12c328810c917ea3df423228e41ce2331185a33))
* **pipeline:** publish skipped status before completion ([8540768](https://github.com/amrmoustafa123/mergecheck/commit/854076859361b169486ddcfd1454e4f4768f289a))
* remove old test ([1fe75df](https://github.com/amrmoustafa123/mergecheck/commit/1fe75df6f088bafa9bab3da325338c668df39e0d))
* **repos:** fix arrow syntax and keyboard handling in repo row log selection ([ec0106e](https://github.com/amrmoustafa123/mergecheck/commit/ec0106e38c7bc4d4ad270d7db9b4d647f9daad7c))
* resolve leftover conflict markers and duplicate tests from rebase ([b3f1624](https://github.com/amrmoustafa123/mergecheck/commit/b3f16245386263c2008a90e56fce034e64b0c247))
* resolve pipeline build errors and add webhook auto-description ([4afebdf](https://github.com/amrmoustafa123/mergecheck/commit/4afebdf7ad55093d467408ae3a7096ddb0cec585))
* **review:** require high-confidence evidence to block ([f063487](https://github.com/amrmoustafa123/mergecheck/commit/f063487bd1ab99e21f6700f994eba21cc3a9527f))
* **reviews:** keep suggestion markers stable across commits ([8896be4](https://github.com/amrmoustafa123/mergecheck/commit/8896be4fc593b8cadfbd5fccf940e3ed552684b6))
* **reviews:** upsert inline comments across all pages ([a7e6b43](https://github.com/amrmoustafa123/mergecheck/commit/a7e6b43a252efa11102f3ddc4dfece1bca2b92e3))
* **sandbox:** preserve command status while collecting metrics ([5eba0f9](https://github.com/amrmoustafa123/mergecheck/commit/5eba0f965175a752389533d4b1ac88daf151038c))
* **sandbox:** quote workdirs in shell commands ([bc5d9b8](https://github.com/amrmoustafa123/mergecheck/commit/bc5d9b8b68d5b1af985fdfc19964005a179f8beb))
* **sandbox:** quote workdirs in shell commands ([5ba0966](https://github.com/amrmoustafa123/mergecheck/commit/5ba0966bac624c7dddeb67449a336ed878c63fb0))
* **scan:** downgrade only explicit synthetic credentials ([eb7b7e5](https://github.com/amrmoustafa123/mergecheck/commit/eb7b7e5593228d635e4dbe7396e016535fcd7f39))
* **server:** complete health JSON test ([77d46c0](https://github.com/amrmoustafa123/mergecheck/commit/77d46c0498d66d8d346c3a35b32043b40fa349ff))
* **server:** remove unauthenticated command endpoint ([9916ca3](https://github.com/amrmoustafa123/mergecheck/commit/9916ca3246439e843115d10757fd514efc2da603))
* syntax issue in pr-auto-process.yml ([409ee81](https://github.com/amrmoustafa123/mergecheck/commit/409ee8103b3380a7ce0cd5831bc05d37f3d337ae))
* **testpg:** quote dynamically generated schema identifiers ([4ca13bb](https://github.com/amrmoustafa123/mergecheck/commit/4ca13bb2a39f6ba46e1cb886286ad88034cb64ca))
* update APP_ID secret name in workflow ([4d73762](https://github.com/amrmoustafa123/mergecheck/commit/4d73762aeb5a8c9a94b2fff2cf0172194fa5180c))

## [Unreleased]

### Added
### Changed
### Deprecated
### Removed
### Fixed

## [1.0.0] - 2024-01-01

### Added
- Initial release of MergeCheck

- AI-powered PR security review
- Automated load testing sandbox
- Kubernetes ephemeral job execution
- GitHub webhook integration
- Gemini AI verdict engine

### Changed
- N/A

### Deprecated
- N/A

### Removed
- N/A

### Fixed
- N/A
