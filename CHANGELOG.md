# Changelog

## [0.9.0](https://github.com/peterjokumsen/ci-reporting/compare/v0.8.0...v0.9.0) (2027-01-01)


### ⚠ BREAKING CHANGES

* **sonar:** remove standalone sonar-local scanner ([#179](https://github.com/peterjokumsen/ci-reporting/issues/179))

### Features

* **sonar:** remove standalone sonar-local scanner ([#179](https://github.com/peterjokumsen/ci-reporting/issues/179)) ([065f418](https://github.com/peterjokumsen/ci-reporting/commit/065f41833865fcf5fb657751e0f6c76aa1cb2288))


### Bug Fixes

* **dogfood:** bind artifacts to producer job and attempt provenance ([#177](https://github.com/peterjokumsen/ci-reporting/issues/177)) ([4561585](https://github.com/peterjokumsen/ci-reporting/commit/4561585c0ec8335da86368e2446a8c271771f6ac))


### Performance Improvements

* **ci:** speed up Go testing and separate release validation ([#173](https://github.com/peterjokumsen/ci-reporting/issues/173)) ([78881ab](https://github.com/peterjokumsen/ci-reporting/commit/78881abfca88d08407e98acec6e2e70a72df2521))

## [0.8.0](https://github.com/peterjokumsen/ci-reporting/compare/v0.7.0...v0.8.0) (2027-01-01)


### Features

* **ci:** split Go build and unit-test jobs ([#162](https://github.com/peterjokumsen/ci-reporting/issues/162)) ([#163](https://github.com/peterjokumsen/ci-reporting/issues/163)) ([1439b9b](https://github.com/peterjokumsen/ci-reporting/commit/1439b9b761316c92c6ff0f581928f316d90486c1))
* **ci:** split web build and unit-test jobs ([#162](https://github.com/peterjokumsen/ci-reporting/issues/162)) ([#164](https://github.com/peterjokumsen/ci-reporting/issues/164)) ([310b4a3](https://github.com/peterjokumsen/ci-reporting/commit/310b4a38515b231efc97208103ef2f2afdcd6df2))
* **readiness:** upgrade dogfood pin to v0.7.0 and record consumer evidence ([#168](https://github.com/peterjokumsen/ci-reporting/issues/168)) ([ae27900](https://github.com/peterjokumsen/ci-reporting/commit/ae27900d19b0e14d7d1a59f5b269050b2bb08322))


### Bug Fixes

* **security:** reconcile v0.7.0 hardening evidence and Sonar gate literal ([#167](https://github.com/peterjokumsen/ci-reporting/issues/167)) ([32440d7](https://github.com/peterjokumsen/ci-reporting/commit/32440d707c7f8a535a8398c90d3120b479e27788))
* **sonar:** isolate coverage subprocess environment with allowlist ([#172](https://github.com/peterjokumsen/ci-reporting/issues/172)) ([4647676](https://github.com/peterjokumsen/ci-reporting/commit/4647676e7dc70b03148d4aaf7f4f3752cdf926cb))

## [0.7.0](https://github.com/peterjokumsen/ci-reporting/compare/v0.6.0...v0.7.0) (2026-12-31)


### Features

* **release:** harden packaging verification, recovery rehearsal and rollback guidance ([#100](https://github.com/peterjokumsen/ci-reporting/issues/100)) ([#144](https://github.com/peterjokumsen/ci-reporting/issues/144)) ([3499c29](https://github.com/peterjokumsen/ci-reporting/commit/3499c299ae5834c761f2a1b547b81e524c18657f))
* **security:** harden untrusted archives, credentials and release boundaries ([#101](https://github.com/peterjokumsen/ci-reporting/issues/101)) ([#143](https://github.com/peterjokumsen/ci-reporting/issues/143)) ([33ee49a](https://github.com/peterjokumsen/ci-reporting/commit/33ee49a9387ba12fdc4d23f4231cfc83b78484a2))
* **sonar:** consolidate canonical v1 local contract and coverage config ([#153](https://github.com/peterjokumsen/ci-reporting/issues/153)) ([affc921](https://github.com/peterjokumsen/ci-reporting/commit/affc9218438b7a0ba3b3c35d0604b24c408ae86a))
* **sonar:** distribute standalone CLI through release lifecycle ([#157](https://github.com/peterjokumsen/ci-reporting/issues/157)) ([63f4633](https://github.com/peterjokumsen/ci-reporting/commit/63f46337a421c7696061cec44f76e1392153eeeb))


### Bug Fixes

* **release:** verify REST release identity and separate published verification ([#100](https://github.com/peterjokumsen/ci-reporting/issues/100), [#105](https://github.com/peterjokumsen/ci-reporting/issues/105)) ([#160](https://github.com/peterjokumsen/ci-reporting/issues/160)) ([bbc22ce](https://github.com/peterjokumsen/ci-reporting/commit/bbc22ce791f5d968737be166851e395b007c6045))
* **security:** bind workflow helpers to immutable commits and bound archive processing ([#101](https://github.com/peterjokumsen/ci-reporting/issues/101)) ([#159](https://github.com/peterjokumsen/ci-reporting/issues/159)) ([f029eac](https://github.com/peterjokumsen/ci-reporting/commit/f029eac6365bc78f92b271f75938cfceed46d8e4))
* **sonar:** harden candidate provenance, isolation and attribution ([#154](https://github.com/peterjokumsen/ci-reporting/issues/154)) ([fd9d703](https://github.com/peterjokumsen/ci-reporting/commit/fd9d70375dbc31060589eca90b72755d8adb1c74))
* **sonar:** verify local Sonar capability and analysis mode safely ([#155](https://github.com/peterjokumsen/ci-reporting/issues/155)) ([02dff38](https://github.com/peterjokumsen/ci-reporting/commit/02dff38b764d5febced790346e756cb6e87400c0))

## [0.6.0](https://github.com/peterjokumsen/ci-reporting/compare/v0.5.0...v0.6.0) (2026-12-30)


### Features

* **contracts:** freeze schemas, fixtures and public API snapshots ([#99](https://github.com/peterjokumsen/ci-reporting/issues/99)) ([#139](https://github.com/peterjokumsen/ci-reporting/issues/139)) ([7d384cb](https://github.com/peterjokumsen/ci-reporting/commit/7d384cbc0a42cc24a672426edc162701a3d7078d))
* **reporting:** harden partial reports, diagnostics and retries ([#102](https://github.com/peterjokumsen/ci-reporting/issues/102)) ([#140](https://github.com/peterjokumsen/ci-reporting/issues/140)) ([aedf350](https://github.com/peterjokumsen/ci-reporting/commit/aedf350fb921a91f53cd13c2605fc974ef88aee1))
* **sonar:** add isolated local runner and result contract ([#149](https://github.com/peterjokumsen/ci-reporting/issues/149)) ([4cd9c06](https://github.com/peterjokumsen/ci-reporting/commit/4cd9c06dcd89bf5fe63967c6ba393beddf14ebb9))
* **sonar:** share coverage preparation and pin scanner config ([#148](https://github.com/peterjokumsen/ci-reporting/issues/148)) ([be8138a](https://github.com/peterjokumsen/ci-reporting/commit/be8138a697a247d079ff6d1162a30b5b6cbde413))


### Bug Fixes

* **visual:** distinguish un-compared screenshots from unchanged ([#137](https://github.com/peterjokumsen/ci-reporting/issues/137)) ([#138](https://github.com/peterjokumsen/ci-reporting/issues/138)) ([f38c7a6](https://github.com/peterjokumsen/ci-reporting/commit/f38c7a6f279e1f4a9386aea81186c6d6823f659d))

## [0.5.0](https://github.com/peterjokumsen/ci-reporting/compare/v0.4.1...v0.5.0) (2026-12-30)


### Features

* **baseline:** select compatible baselines per project ([#118](https://github.com/peterjokumsen/ci-reporting/issues/118)) ([#131](https://github.com/peterjokumsen/ci-reporting/issues/131)) ([5e41f49](https://github.com/peterjokumsen/ci-reporting/commit/5e41f49f94767377fc5d7b027ef5a883bae6c4ad))
* consolidate consumer dogfood lanes ([#116](https://github.com/peterjokumsen/ci-reporting/issues/116)) ([#120](https://github.com/peterjokumsen/ci-reporting/issues/120)) ([1ef73df](https://github.com/peterjokumsen/ci-reporting/commit/1ef73dfc249f06cc96d16d7084ccf645f14fb298))
* consolidate dogfooding entrypoint ([#116](https://github.com/peterjokumsen/ci-reporting/issues/116)) ([#121](https://github.com/peterjokumsen/ci-reporting/issues/121)) ([7d08059](https://github.com/peterjokumsen/ci-reporting/commit/7d08059741d133cfb3d7062653aff08e5a66cdb7))
* define per-project visual evidence contracts ([#124](https://github.com/peterjokumsen/ci-reporting/issues/124)) ([#130](https://github.com/peterjokumsen/ci-reporting/issues/130)) ([e99fe2b](https://github.com/peterjokumsen/ci-reporting/commit/e99fe2bc0ba474a433e26e659fe82adeb8c81e28))
* **retention:** preserve per-project visual evidence across nightly assembly ([#124](https://github.com/peterjokumsen/ci-reporting/issues/124)) ([#132](https://github.com/peterjokumsen/ci-reporting/issues/132)) ([deb6f75](https://github.com/peterjokumsen/ci-reporting/commit/deb6f758963b8f53b048ab81021f8dd9dab01462))
* **viewer:** distinguish retained visual evidence from latest CI results ([#124](https://github.com/peterjokumsen/ci-reporting/issues/124)) ([#134](https://github.com/peterjokumsen/ci-reporting/issues/134)) ([0add6c4](https://github.com/peterjokumsen/ci-reporting/commit/0add6c4ab08522c4d936025d39036399ccbc6d7b))
* **workflow:** integrate trusted snapshot discovery and per-project retention ([#124](https://github.com/peterjokumsen/ci-reporting/issues/124)) ([#133](https://github.com/peterjokumsen/ci-reporting/issues/133)) ([84daff8](https://github.com/peterjokumsen/ci-reporting/commit/84daff8d238a73dc10850d61e4d9a58cdb918cf4))

## [0.4.1](https://github.com/peterjokumsen/ci-reporting/compare/v0.4.0...v0.4.1) (2026-12-29)


### Bug Fixes

* **baseline:** scope run listing and record attempt provenance ([#97](https://github.com/peterjokumsen/ci-reporting/issues/97)) ([570a4c6](https://github.com/peterjokumsen/ci-reporting/commit/570a4c69e0a0835fd6cf31ab58701ed0485399c3))

## [0.4.0](https://github.com/peterjokumsen/ci-reporting/compare/v0.3.0...v0.4.0) (2026-12-28)


### Features

* **web:** add overview results summary and coverage meters ([#72](https://github.com/peterjokumsen/ci-reporting/issues/72)) ([#91](https://github.com/peterjokumsen/ci-reporting/issues/91)) ([b4ce886](https://github.com/peterjokumsen/ci-reporting/commit/b4ce886588f4a31ee8ebedebf997607dfd0dc7cc))
* **web:** add URL-backed section navigation and report index links ([#70](https://github.com/peterjokumsen/ci-reporting/issues/70)) ([#89](https://github.com/peterjokumsen/ci-reporting/issues/89)) ([1811a4f](https://github.com/peterjokumsen/ci-reporting/commit/1811a4f4627da3b766d3868092813fb06965e4f7))
* **web:** improve report metadata readability and landing cards ([#73](https://github.com/peterjokumsen/ci-reporting/issues/73)) ([#92](https://github.com/peterjokumsen/ci-reporting/issues/92)) ([fcf4451](https://github.com/peterjokumsen/ci-reporting/commit/fcf4451590706037dbce16f5f7bdad5b53fba1b9))
* **web:** improve responsive screenshot gallery and comparison layout ([#74](https://github.com/peterjokumsen/ci-reporting/issues/74)) ([#93](https://github.com/peterjokumsen/ci-reporting/issues/93)) ([fd25375](https://github.com/peterjokumsen/ci-reporting/commit/fd25375d5872f53a85b2ea5a570049de06f058d4))
* **web:** make dashboard sections capability-aware and clarify unavailable states ([#71](https://github.com/peterjokumsen/ci-reporting/issues/71)) ([#90](https://github.com/peterjokumsen/ci-reporting/issues/90)) ([56d6b33](https://github.com/peterjokumsen/ci-reporting/commit/56d6b334d2989fb54d25947d14cf92a19a2187cc))
* **web:** show consumer repository identity and unify headers ([#69](https://github.com/peterjokumsen/ci-reporting/issues/69)) ([#88](https://github.com/peterjokumsen/ci-reporting/issues/88)) ([75ba357](https://github.com/peterjokumsen/ci-reporting/commit/75ba35703dbebdb30947291ca90c215f19dac86e))

## [0.3.0](https://github.com/peterjokumsen/ci-reporting/compare/v0.2.0...v0.3.0) (2026-12-28)


### Features

* **dogfood:** add minimal reusable-report lane and opt-in rich lane ([#77](https://github.com/peterjokumsen/ci-reporting/issues/77)) ([a82e97e](https://github.com/peterjokumsen/ci-reporting/commit/a82e97e18122021d27a8db59ec1e1da3807680bf))
* **reporting:** extract generic evidence collection and dashboard generation ([#75](https://github.com/peterjokumsen/ci-reporting/issues/75)) ([40ca663](https://github.com/peterjokumsen/ci-reporting/commit/40ca6634a6e7d8f77fb0c0bf5204bff2499d44bc))
* **workflow:** add end-to-end reusable report workflow ([#76](https://github.com/peterjokumsen/ci-reporting/issues/76)) ([1a8f02e](https://github.com/peterjokumsen/ci-reporting/commit/1a8f02e0f64582b3e7c2e569a90eec17b3a68ed5))

## [0.2.0](https://github.com/peterjokumsen/ci-reporting/compare/v0.1.0...v0.2.0) (2026-12-28)


### Features

* **dogfood:** capture viewer screenshots and visual metadata ([#62](https://github.com/peterjokumsen/ci-reporting/issues/62)) ([e98274d](https://github.com/peterjokumsen/ci-reporting/commit/e98274d40b28aaf4b3093c1b343b368f83e8cbf7))
* **dogfood:** produce dashboard from real CI evidence ([#61](https://github.com/peterjokumsen/ci-reporting/issues/61)) ([3a67438](https://github.com/peterjokumsen/ci-reporting/commit/3a67438fad98a477a15f0fdbfa2908b280fef5bd))
* **dogfood:** publish trusted Pages snapshots with bounded retention ([#64](https://github.com/peterjokumsen/ci-reporting/issues/64)) ([6fadf64](https://github.com/peterjokumsen/ci-reporting/commit/6fadf642acf687d9b98d904b5f87a53ee8f8622e))
* **dogfood:** report from candidate source and released consumer lanes ([#63](https://github.com/peterjokumsen/ci-reporting/issues/63)) ([262d229](https://github.com/peterjokumsen/ci-reporting/commit/262d2294d2da5e7e7f0e09ad274ec742c7f0835e))
* **release:** add resumable release lifecycle engine ([#56](https://github.com/peterjokumsen/ci-reporting/issues/56)) ([65ccf2d](https://github.com/peterjokumsen/ci-reporting/commit/65ccf2d57616ba17b3bbd61aef13a1e943d21288))


### Bug Fixes

* **dogfood:** pass GitHub token to baseline selection ([#66](https://github.com/peterjokumsen/ci-reporting/issues/66)) ([8a83f0a](https://github.com/peterjokumsen/ci-reporting/commit/8a83f0a6306df1f572bd278672e397930f6b7e7c))
* **release:** harden release workflow orchestration and recovery ([#57](https://github.com/peterjokumsen/ci-reporting/issues/57)) ([33f5bb5](https://github.com/peterjokumsen/ci-reporting/commit/33f5bb5165cbd2cd0fe017c39bd233786ded717c))

## 0.1.0 (2026-12-28)


### Features

* add affected-project reporting ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#41](https://github.com/peterjokumsen/ci-reporting/issues/41)) ([c1fcd52](https://github.com/peterjokumsen/ci-reporting/commit/c1fcd52d155436a6d20d65dad6fc9e1897fe939f))
* add comparison viewer ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#36](https://github.com/peterjokumsen/ci-reporting/issues/36)) ([65c71e8](https://github.com/peterjokumsen/ci-reporting/commit/65c71e8fa291ea5caf3533ef79a4b0ce65ad3bec))
* add dashboard data loading ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#39](https://github.com/peterjokumsen/ci-reporting/issues/39)) ([53d0bd1](https://github.com/peterjokumsen/ci-reporting/commit/53d0bd1f2bdae952c41e0ba0914a4eed0d2bb803))
* add filter controls and report header ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#33](https://github.com/peterjokumsen/ci-reporting/issues/33)) ([716fc32](https://github.com/peterjokumsen/ci-reporting/commit/716fc325068bbd2dfb3c86c9872becf38afb88c9))
* add filtering, metrics and expected coverage ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#31](https://github.com/peterjokumsen/ci-reporting/issues/31)) ([62cccca](https://github.com/peterjokumsen/ci-reporting/commit/62ccccaa54716f000885b783f0ac175a94ec913b))
* add generic dashboard contract and synthetic fixtures ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#38](https://github.com/peterjokumsen/ci-reporting/issues/38)) ([0674fa8](https://github.com/peterjokumsen/ci-reporting/commit/0674fa840c46cf998411795e0b26f7a08093fc18))
* add optional Nx execution reports ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#42](https://github.com/peterjokumsen/ci-reporting/issues/42)) ([632419f](https://github.com/peterjokumsen/ci-reporting/commit/632419f50348035016270332c76142e384e421a9))
* add report state management ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#37](https://github.com/peterjokumsen/ci-reporting/issues/37)) ([53ccce9](https://github.com/peterjokumsen/ci-reporting/commit/53ccce9e334568439831af00f06169767ee29afe))
* add screenshot coverage matrix ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#35](https://github.com/peterjokumsen/ci-reporting/issues/35)) ([08d1af4](https://github.com/peterjokumsen/ci-reporting/commit/08d1af46cf282a74727364c1b0b4cd028b5a4efb))
* add screenshot gallery ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#34](https://github.com/peterjokumsen/ci-reporting/issues/34)) ([1a7b592](https://github.com/peterjokumsen/ci-reporting/commit/1a7b59254dc96ea9245e545b4255acb95dedc42b))
* add screenshot manifest loading and provenance ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#30](https://github.com/peterjokumsen/ci-reporting/issues/30)) ([e4b6f2a](https://github.com/peterjokumsen/ci-reporting/commit/e4b6f2a947b461b125ff185c67088b3a094e837a))
* add shareable report URLs ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#32](https://github.com/peterjokumsen/ci-reporting/issues/32)) ([fbab552](https://github.com/peterjokumsen/ci-reporting/commit/fbab55241c6b742cf003c0c9b3acc5e8a00a9f9f))
* add shared report theming and application shell ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#29](https://github.com/peterjokumsen/ci-reporting/issues/29)) ([7e61007](https://github.com/peterjokumsen/ci-reporting/commit/7e6100752d968f7d157a77732385eb8803ac7bb6))
* add test and quality reporting ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#43](https://github.com/peterjokumsen/ci-reporting/issues/43)) ([db6761e](https://github.com/peterjokumsen/ci-reporting/commit/db6761eecfa1348b13735cdc13e9cec27ec2bbe2))
* add workflow overview and checks ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#40](https://github.com/peterjokumsen/ci-reporting/issues/40)) ([93283f9](https://github.com/peterjokumsen/ci-reporting/commit/93283f90fe35f18e17779e431eacd0e433f16b81))
* automate releases with release-please ([#50](https://github.com/peterjokumsen/ci-reporting/issues/50)) ([b9bef40](https://github.com/peterjokumsen/ci-reporting/commit/b9bef40923c79dcbfe42fd66f745a4ea25a49ad8))
* finalize release packaging and CLI integration validation ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#44](https://github.com/peterjokumsen/ci-reporting/issues/44)) ([85f205e](https://github.com/peterjokumsen/ci-reporting/commit/85f205eaeab1832f25d748aa29b5889c036110f3))
* harden publishing workflow and release asset versioning ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#46](https://github.com/peterjokumsen/ci-reporting/issues/46)) ([1c9e378](https://github.com/peterjokumsen/ci-reporting/commit/1c9e3787d42f73b366f3f1fdd2d5265ff28b4026))
* implement publish-report composite action ([#3](https://github.com/peterjokumsen/ci-reporting/issues/3)) ([#18](https://github.com/peterjokumsen/ci-reporting/issues/18)) ([7c3ad2c](https://github.com/peterjokumsen/ci-reporting/commit/7c3ad2ca615f4bbfc2638eb8e979e0918af04495))
* scaffold standalone Angular report viewer and CI web job ([#1](https://github.com/peterjokumsen/ci-reporting/issues/1)) ([#28](https://github.com/peterjokumsen/ci-reporting/issues/28)) ([db40f14](https://github.com/peterjokumsen/ci-reporting/commit/db40f14c122617e6e5890e7d9a998f59a7deeb4f))
* wire up baseline subcommand CLI flags ([#2](https://github.com/peterjokumsen/ci-reporting/issues/2)) ([#11](https://github.com/peterjokumsen/ci-reporting/issues/11)) ([dc9786c](https://github.com/peterjokumsen/ci-reporting/commit/dc9786c17c6b61f1af6bff3f6c43763722c32b3b))


### Bug Fixes

* correct create-github-app-token action SHA ([#51](https://github.com/peterjokumsen/ci-reporting/issues/51)) ([16dbef7](https://github.com/peterjokumsen/ci-reporting/commit/16dbef7f9bb13ce551f4ea2a259ad548db9c8aaf))
* correct pnpm/action-setup commit SHA ([#8](https://github.com/peterjokumsen/ci-reporting/issues/8)) ([22eb81d](https://github.com/peterjokumsen/ci-reporting/commit/22eb81dfed8c680db39fdadf017fb1e49887ef0b))
* quote on key and pin actions ([#9](https://github.com/peterjokumsen/ci-reporting/issues/9)) ([9556779](https://github.com/peterjokumsen/ci-reporting/commit/9556779767487176ebfbdc97b16134ff97bbe65f))
* resolve release workflow warnings and improve run names ([#53](https://github.com/peterjokumsen/ci-reporting/issues/53)) ([9b021d9](https://github.com/peterjokumsen/ci-reporting/commit/9b021d9c2b88c45c4ab82960cccbe8a0597e461e))
* update Node actions to Node 24 runtimes ([#54](https://github.com/peterjokumsen/ci-reporting/issues/54)) ([9da7b86](https://github.com/peterjokumsen/ci-reporting/commit/9da7b86a2291ebde3a9e226e8ab47e49d0d7e9c8))
