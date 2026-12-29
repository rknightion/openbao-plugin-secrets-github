# Changelog

## [0.2.4](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.2.3...v0.2.4) (2026-12-29)


### Bug Fixes

* parse comma-separated permission pairs consistently ([#475](https://github.com/rknightion/openbao-plugin-secrets-github/issues/475)) ([c281ae5](https://github.com/rknightion/openbao-plugin-secrets-github/commit/c281ae5c791a51173f26f25a9cd617bcdae99bb5))
* use a consistent source-build user agent and normalise HTTPS ports ([#477](https://github.com/rknightion/openbao-plugin-secrets-github/issues/477)) ([07cc1ba](https://github.com/rknightion/openbao-plugin-secrets-github/commit/07cc1ba0f112f90d8dc8a0c9d3e47c2e00669218))

## [0.2.3](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.2.2...v0.2.3) (2026-12-27)


### Bug Fixes

* align plugin help and installation discovery with the API ([#425](https://github.com/rknightion/openbao-plugin-secrets-github/issues/425)) ([0a4a464](https://github.com/rknightion/openbao-plugin-secrets-github/commit/0a4a46408cdb296734f70a996796d4c438a785f8))
* bound retries for GitHub installation operations ([#427](https://github.com/rknightion/openbao-plugin-secrets-github/issues/427)) ([d585479](https://github.com/rknightion/openbao-plugin-secrets-github/commit/d585479046f5d8e27ebb9a898b3a00d730eb1f9f))
* **dashboard:** aggregate all labels in token creation count Stat panels ([#444](https://github.com/rknightion/openbao-plugin-secrets-github/issues/444)) ([b799a9d](https://github.com/rknightion/openbao-plugin-secrets-github/commit/b799a9dedc61531387e45737dcebc7838c4c0079))
* migrate the plugin dashboard to stat and time series panels ([#430](https://github.com/rknightion/openbao-plugin-secrets-github/issues/430)) ([7469638](https://github.com/rknightion/openbao-plugin-secrets-github/commit/7469638fe702570d358a77b1d359544d09bc61a4))
* **release:** guard publish workflow against overwriting existing tags and assets ([#442](https://github.com/rknightion/openbao-plugin-secrets-github/issues/442)) ([ae5f02e](https://github.com/rknightion/openbao-plugin-secrets-github/commit/ae5f02e3558ebcce8e0eaebbd1e70a1a4fd12c47))
* **release:** include LICENSE and NOTICE in OCI images and GitHub releases ([#437](https://github.com/rknightion/openbao-plugin-secrets-github/issues/437)) ([b093ba2](https://github.com/rknightion/openbao-plugin-secrets-github/commit/b093ba2a525843699bdfeb5fad4d0bec5596908a))

## [0.2.2](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.2.1...v0.2.2) (2026-12-24)


### Features

* accept PKCS[#8](https://github.com/rknightion/openbao-plugin-secrets-github/issues/8) RSA private keys in github/config ([#409](https://github.com/rknightion/openbao-plugin-secrets-github/issues/409)) ([5943337](https://github.com/rknightion/openbao-plugin-secrets-github/commit/5943337d23eb310a775ed6395d93e8d5d12240ca))
* add detailed metadata option to installations path ([#407](https://github.com/rknightion/openbao-plugin-secrets-github/issues/407)) ([b624c0e](https://github.com/rknightion/openbao-plugin-secrets-github/commit/b624c0e2a8cd6c3c434b8fbbd1557cc4cfec2f71))
* surface GitHub rate-limit headers and upstream error counter ([#402](https://github.com/rknightion/openbao-plugin-secrets-github/issues/402)) ([27755d3](https://github.com/rknightion/openbao-plugin-secrets-github/commit/27755d3e70e74cad93c8d05b84e9f0ab6a0fdec9))


### Bug Fixes

* decouple config reload from in-flight GitHub calls ([#401](https://github.com/rknightion/openbao-plugin-secrets-github/issues/401)) ([9b67e8c](https://github.com/rknightion/openbao-plugin-secrets-github/commit/9b67e8c49f49a15f75bedbbaf785381fa91dc472))
* **deps:** update module github.com/prometheus/common to v0.75.0 ([#382](https://github.com/rknightion/openbao-plugin-secrets-github/issues/382)) ([f1e8a00](https://github.com/rknightion/openbao-plugin-secrets-github/commit/f1e8a00ff2d77056749e2fea2b5e4537fe63a092))
* enable HTTP/2 and reuse revocation HTTP transport ([#398](https://github.com/rknightion/openbao-plugin-secrets-github/issues/398)) ([93fed59](https://github.com/rknightion/openbao-plugin-secrets-github/commit/93fed593dbf4aa84d334b34c2458c425f32c957d))
* request 100 installations per page and stop org lookup on match ([#400](https://github.com/rknightion/openbao-plugin-secrets-github/issues/400)) ([7930bc7](https://github.com/rknightion/openbao-plugin-secrets-github/commit/7930bc72560bcc265f9b7bb6b75f7dabc4f20ec1))
* validate config fields, reject negative IDs and return 400 when unconfigured ([#408](https://github.com/rknightion/openbao-plugin-secrets-github/issues/408)) ([dff2dcc](https://github.com/rknightion/openbao-plugin-secrets-github/commit/dff2dccb00e0867a559eec13b09b89935410d0aa))

## [0.2.1](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.2.0...v0.2.1) (2026-12-22)


### Bug Fixes

* tag the image index with the linux/arm64 v8 variant ([#272](https://github.com/rknightion/openbao-plugin-secrets-github/issues/272)) ([21840b3](https://github.com/rknightion/openbao-plugin-secrets-github/commit/21840b33ae48def2a2c406889f23755ae1af61a9))

## [0.2.0](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.1.7...v0.2.0) (2026-12-12)


### ⚠ BREAKING CHANGES

* bind revocation to the issuer, require HTTPS and bound API responses ([#296](https://github.com/rknightion/openbao-plugin-secrets-github/issues/296))

### Bug Fixes

* bind revocation to the issuer, require HTTPS and bound API responses ([#296](https://github.com/rknightion/openbao-plugin-secrets-github/issues/296)) ([91d2a58](https://github.com/rknightion/openbao-plugin-secrets-github/commit/91d2a58451100bbdfc7f616036f01b13f851e39e))
* **deps:** build with Go 1.27.5 for GO-2026-7052/7051/7038 ([#292](https://github.com/rknightion/openbao-plugin-secrets-github/issues/292)) ([642aac3](https://github.com/rknightion/openbao-plugin-secrets-github/commit/642aac3420945362fb5186009ca289e7147b600b))

## [0.1.7](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.1.6...v0.1.7) (2026-12-06)


### Features

* add SealWrapStorage on config and Sensitive DisplayAttrs on prv_key ([#265](https://github.com/rknightion/openbao-plugin-secrets-github/issues/265)) ([1df6827](https://github.com/rknightion/openbao-plugin-secrets-github/commit/1df68275bc28b6600c9b1e8e526724e7870623e5))
* close idle HTTP connections on backend Clean and Invalidate ([#261](https://github.com/rknightion/openbao-plugin-secrets-github/issues/261)) ([8d5e927](https://github.com/rknightion/openbao-plugin-secrets-github/commit/8d5e927458de79412440f24cc8fdd5890b865ff7))
* reject empty token constraints (port upstream e84e769) ([#263](https://github.com/rknightion/openbao-plugin-secrets-github/issues/263)) ([a930f55](https://github.com/rknightion/openbao-plugin-secrets-github/commit/a930f5530e4c59f482b95b4efb124276fa0a7338))
* support OpenBao ListPage pagination (after/limit) on permissionsets ([#259](https://github.com/rknightion/openbao-plugin-secrets-github/issues/259)) ([ceb1d72](https://github.com/rknightion/openbao-plugin-secrets-github/commit/ceb1d72dcc157afc8dc9d9fceea73ae239be2845))


### Bug Fixes

* clear omitted constraints on permission-set overwrite and propagate storage Put errors ([#267](https://github.com/rknightion/openbao-plugin-secrets-github/issues/267)) ([b2df111](https://github.com/rknightion/openbao-plugin-secrets-github/commit/b2df11123698eb1e7984fd62fdb06723774853bd))
* close nil-client race when config changes during client creation ([#241](https://github.com/rknightion/openbao-plugin-secrets-github/issues/241)) ([9277323](https://github.com/rknightion/openbao-plugin-secrets-github/commit/9277323dd6fd1c65d6054702b2ede1303e3aed69))
* preserve GHES base_url prefix, guard metadata trimming, and close page bodies ([#256](https://github.com/rknightion/openbao-plugin-secrets-github/issues/256)) ([ba63de1](https://github.com/rknightion/openbao-plugin-secrets-github/commit/ba63de18c5949568e45f3b4bbc09fb0fa99bc038))
* record revocation failures in metrics and logs ([#236](https://github.com/rknightion/openbao-plugin-secrets-github/issues/236)) ([ae31bb8](https://github.com/rknightion/openbao-plugin-secrets-github/commit/ae31bb8e47ffb3850f5ac2c581fa1f24cbf9badc))
* register installationsDuration Prometheus metric ([#238](https://github.com/rknightion/openbao-plugin-secrets-github/issues/238)) ([3f730f9](https://github.com/rknightion/openbao-plugin-secrets-github/commit/3f730f9c0a0a0725a4bb00054485ad75fe0d6f5a))
* require private key when changing base_url in config ([#244](https://github.com/rknightion/openbao-plugin-secrets-github/issues/244)) ([fbad748](https://github.com/rknightion/openbao-plugin-secrets-github/commit/fbad748fe5dac9b7f2a3e1fb1d20e7e8b2bd78ca))
* validate fields, lock writes, and propagate storage errors on permission sets ([#246](https://github.com/rknightion/openbao-plugin-secrets-github/issues/246)) ([9df6fe4](https://github.com/rknightion/openbao-plugin-secrets-github/commit/9df6fe4a728fc7d4385a8b2d2530b1edccffacea))

## [0.1.6](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.1.5...v0.1.6) (2026-11-30)


### Bug Fixes

* **deps:** build with Go 1.27.4 ([#103](https://github.com/rknightion/openbao-plugin-secrets-github/issues/103)) ([76353d4](https://github.com/rknightion/openbao-plugin-secrets-github/commit/76353d4f6084bee8ba89c22fd5ceb7bdf361e594))
* **deps:** update module github.com/prometheus/common to v0.74.0 ([#114](https://github.com/rknightion/openbao-plugin-secrets-github/issues/114)) ([9c93914](https://github.com/rknightion/openbao-plugin-secrets-github/commit/9c93914d09448f8bb9e957485e408504334f4d1d))

## [0.1.5](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.1.4...v0.1.5) (2026-10-30)


### Bug Fixes

* **deps:** update module github.com/prometheus/common to v0.73.1 ([#92](https://github.com/rknightion/openbao-plugin-secrets-github/issues/92)) ([6f43e74](https://github.com/rknightion/openbao-plugin-secrets-github/commit/6f43e74b7a3fdc83e412c6e2e651f001458dac3c))

## [0.1.4](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.1.3...v0.1.4) (2026-10-28)


### Bug Fixes

* **deps:** update module github.com/prometheus/common to v0.73.0 ([#87](https://github.com/rknightion/openbao-plugin-secrets-github/issues/87)) ([3b6721e](https://github.com/rknightion/openbao-plugin-secrets-github/commit/3b6721e76083c101cef9af00d3aaa425fb169e86))
* **token:** forward token minting from standbys to the active node ([#84](https://github.com/rknightion/openbao-plugin-secrets-github/issues/84)) ([711c62f](https://github.com/rknightion/openbao-plugin-secrets-github/commit/711c62f59ebbdc57c06268a8533daf45b02fa6e1))

## [0.1.3](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.1.2...v0.1.3) (2026-10-21)


### Bug Fixes

* author is Rob Knight, not Rob Knighton ([fc667a4](https://github.com/rknightion/openbao-plugin-secrets-github/commit/fc667a42a899cf837a4173c706154f3dfa5e830a))
* **deps:** Go 1.27.2 and golang.org/x/net v0.60.0 for the stdlib and HTTP/2 fixes ([0f93946](https://github.com/rknightion/openbao-plugin-secrets-github/commit/0f939461f214f8e01e55b880bb656890437f0669))
* **deps:** update Go to 1.27.3 for certificate distrust ([164a822](https://github.com/rknightion/openbao-plugin-secrets-github/commit/164a822464f09fe297055e77c23ef5d717f9d4d0))
* **deps:** update module github.com/openbao/openbao/api/v2 to v2.7.0 ([#44](https://github.com/rknightion/openbao-plugin-secrets-github/issues/44)) ([9ccb1e6](https://github.com/rknightion/openbao-plugin-secrets-github/commit/9ccb1e6b46723ee34b5059bde5a430144eef0d2c))
* **deps:** update module github.com/openbao/openbao/api/v2 to v2.7.1 ([#59](https://github.com/rknightion/openbao-plugin-secrets-github/issues/59)) ([f5b9078](https://github.com/rknightion/openbao-plugin-secrets-github/commit/f5b9078d27fd1fa0afc8eee959c343d095090575))
* **deps:** update module github.com/openbao/openbao/sdk/v2 to v2.7.0 ([#46](https://github.com/rknightion/openbao-plugin-secrets-github/issues/46)) ([94e2c48](https://github.com/rknightion/openbao-plugin-secrets-github/commit/94e2c48eca27e333dd9e453185f0729cf21566e0))
* **deps:** update module github.com/openbao/openbao/sdk/v2 to v2.7.1 ([#53](https://github.com/rknightion/openbao-plugin-secrets-github/issues/53)) ([d156744](https://github.com/rknightion/openbao-plugin-secrets-github/commit/d156744fcd501ed3dd8117fc465f18d2a17769dd))
* **deps:** update module github.com/prometheus/client_golang to v1.25.0 ([#62](https://github.com/rknightion/openbao-plugin-secrets-github/issues/62)) ([458eb33](https://github.com/rknightion/openbao-plugin-secrets-github/commit/458eb33dabc77216b1fd35a4dc4248df4749e778))
* **deps:** update module github.com/prometheus/common to v0.71.0 ([#39](https://github.com/rknightion/openbao-plugin-secrets-github/issues/39)) ([0588008](https://github.com/rknightion/openbao-plugin-secrets-github/commit/05880083dcf4703e9f6b07fba775e25371e0740a))
* **deps:** update module github.com/prometheus/common to v0.72.0 ([#58](https://github.com/rknightion/openbao-plugin-secrets-github/issues/58)) ([38dc1a9](https://github.com/rknightion/openbao-plugin-secrets-github/commit/38dc1a9a36e71ffc4225fb21a5c37b9d6af8ce4a))
* **deps:** update module github.com/prometheus/common to v0.72.1 ([#63](https://github.com/rknightion/openbao-plugin-secrets-github/issues/63)) ([50c6d48](https://github.com/rknightion/openbao-plugin-secrets-github/commit/50c6d488b73e2a041ca97b40328d870c9abc778c))

## [0.1.2](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.1.1...v0.1.2) (2026-08-08)


### Features

* mint release-please's token from the OpenBao broker ([f2c66f0](https://github.com/rknightion/openbao-plugin-secrets-github/commit/f2c66f0dcd0a7659d30c3703d0639e8b6b9223c4)), closes [#23](https://github.com/rknightion/openbao-plugin-secrets-github/issues/23)


### Bug Fixes

* bump Go to 1.26.5, gate CI on govulncheck, drop the PAT from publish ([8f3ab17](https://github.com/rknightion/openbao-plugin-secrets-github/commit/8f3ab17f72130eec6213be5205c4b4efc15162c6)), closes [#25](https://github.com/rknightion/openbao-plugin-secrets-github/issues/25)
* **deps:** update module github.com/bradleyfalzon/ghinstallation/v2 to v2.19.0 ([#18](https://github.com/rknightion/openbao-plugin-secrets-github/issues/18)) ([20f0e40](https://github.com/rknightion/openbao-plugin-secrets-github/commit/20f0e40e5e2f31f1e303b790f357116e08b7e095))
* **deps:** update module github.com/prometheus/client_golang to v1.24.1 ([#19](https://github.com/rknightion/openbao-plugin-secrets-github/issues/19)) ([4b46c0e](https://github.com/rknightion/openbao-plugin-secrets-github/commit/4b46c0e2702e25284b02cdbc038acc8a8ed9fe72))
* harden publish.yml and correct the reproducibility claim ([77a2801](https://github.com/rknightion/openbao-plugin-secrets-github/commit/77a2801d3743c1e0af729800fdfb3acfc39442bc))

## [0.1.1](https://github.com/rknightion/openbao-plugin-secrets-github/compare/v0.1.0...v0.1.1) (2026-08-07)


### Bug Fixes

* attach release assets via gh release upload, not action-gh-release ([d51b756](https://github.com/rknightion/openbao-plugin-secrets-github/commit/d51b75697f4cc026554098b7e0e4eb21d93554f2)), closes [#1](https://github.com/rknightion/openbao-plugin-secrets-github/issues/1)
* restore linker-injected build metadata dropped with .goreleaser.yml ([515a239](https://github.com/rknightion/openbao-plugin-secrets-github/commit/515a2392f8714295b812c2a6800afc49160aeb16)), closes [#1](https://github.com/rknightion/openbao-plugin-secrets-github/issues/1)
* split publish out of release.yml, gated on the release event not action outputs ([48f9f1e](https://github.com/rknightion/openbao-plugin-secrets-github/commit/48f9f1ed8216f4f4a0d5f60bff45c5d1fb71c7cc)), closes [#1](https://github.com/rknightion/openbao-plugin-secrets-github/issues/1)
* use the release-please PAT to update an existing release's assets ([4751660](https://github.com/rknightion/openbao-plugin-secrets-github/commit/47516609b38a64fb91deae4d2437c9372418dca1)), closes [#1](https://github.com/rknightion/openbao-plugin-secrets-github/issues/1)

## 0.1.0 (2026-08-07)


### ⚠ BREAKING CHANGES

* port to the OpenBao SDK

### Features

* add hashed token to responses for correlation with GitHub audit logs ([#163](https://github.com/rknightion/openbao-plugin-secrets-github/issues/163)) ([0ee76ab](https://github.com/rknightion/openbao-plugin-secrets-github/commit/0ee76ab625aaa0fa5fbd36074e662caf016c90b9))
* added a configuration key [hide_repository_metadata] that, if set to true, will minimize the [token.data.repositories] to [token.data.repositories.names] to avoid high memory consumption ([#114](https://github.com/rknightion/openbao-plugin-secrets-github/issues/114)) ([9bfbd38](https://github.com/rknightion/openbao-plugin-secrets-github/commit/9bfbd38431cd4fc3b2403975dd2b63841668a7f3))
* initializes proxy for Transport if needed ([#146](https://github.com/rknightion/openbao-plugin-secrets-github/issues/146)) ([6ddeeb4](https://github.com/rknightion/openbao-plugin-secrets-github/commit/6ddeeb43cc95a3bdbb23d7cf99cebb89245db1b8))
* port to the OpenBao SDK ([8f44f3f](https://github.com/rknightion/openbao-plugin-secrets-github/commit/8f44f3f16d90e07297d0d7fc55165140c61d43cf)), closes [#1](https://github.com/rknightion/openbao-plugin-secrets-github/issues/1)


### Bug Fixes

* client timeouts with &gt;250 repositories ([#161](https://github.com/rknightion/openbao-plugin-secrets-github/issues/161)) ([5ce15ec](https://github.com/rknightion/openbao-plugin-secrets-github/commit/5ce15ecfa5a054a150267a9322d76f2815ee3e62))
* drop stale upstream config and restart module versioning at v0.1.0 ([d850cef](https://github.com/rknightion/openbao-plugin-secrets-github/commit/d850cef87d40781d4f1cbdd74001930d3f65b5b0)), closes [#1](https://github.com/rknightion/openbao-plugin-secrets-github/issues/1)
* keep release-please in 0.x territory for breaking-change commits ([c798aac](https://github.com/rknightion/openbao-plugin-secrets-github/commit/c798aaca7fc049f677423aa962b6b63eb2fb5963)), closes [#1](https://github.com/rknightion/openbao-plugin-secrets-github/issues/1)
* pin the first release-please release to 0.1.0 ([5c02fbc](https://github.com/rknightion/openbao-plugin-secrets-github/commit/5c02fbcd1b198f624c99fdb35b2299aab2080caa)), closes [#1](https://github.com/rknightion/openbao-plugin-secrets-github/issues/1)
* Use a case-insensitive organization name lookup ([#156](https://github.com/rknightion/openbao-plugin-secrets-github/issues/156)) ([109f340](https://github.com/rknightion/openbao-plugin-secrets-github/commit/109f340c4955450c25113e941f97b5555686544c))
