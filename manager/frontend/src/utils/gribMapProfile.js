const GRIB_TEMPERATURE_MAP = 'ecmwf_ifs_01_temperature/v1'
const stageIVProjectionByProfile = new Map([
  ['noaa_stage_iv_conus_apcp/v1', 'ADDP:NOAA_STAGE_IV_CONUS'],
  ['noaa_stage_iv_ak_apcp/v1', 'ADDP:NOAA_STAGE_IV_AK']
])
const precipitationSourceUnitsPerMillimetre = new Map([
  ['ecmwf_ifs_01_precipitation/v1', 0.001],
  ['noaa_gfs_025_precipitation/v1', 1],
  ...Array.from(stageIVProjectionByProfile.keys(), profile => [profile, 1])
])

export function gribRegionalProjectionCode(profile) {
  return stageIVProjectionByProfile.get(profile)
}

export function gribPrecipitationSourceUnitsPerMillimetre(profile) {
  return precipitationSourceUnitsPerMillimetre.get(profile)
}

export function isGRIBMapProfile(profile) {
  return profile === GRIB_TEMPERATURE_MAP || precipitationSourceUnitsPerMillimetre.has(profile)
}
