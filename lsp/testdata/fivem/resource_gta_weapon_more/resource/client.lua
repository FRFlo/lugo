RequestWeaponAsset(`WEAPON_PIS--[[@more_weapon_first]]`, 31, 0)
SetPedAmmo(0, `WEAPON_PIS--[[@more_weapon_second]]`, 10)
SetPedInfiniteAmmo(0, true, `WEAPON_PIS--[[@more_weapon_third]]`)
ShootSingleBulletBetweenCoords(0, 0, 0, 0, 0, 0, 1, true, `WEAPON_PIS--[[@more_weapon_ninth]]`, 0, true, false, 1)
SetPedAmmo(0, `WEAPON_PISTOL`, --[[@more_wrong_ammo]]0)
IsWeaponValid(`WEAPON_PIS--[[@more_global_shadow]]`)
do
 local RequestWeaponAsset = function(...) end
 RequestWeaponAsset(`WEAPON_PIS--[[@more_local_shadow]]`)
end
IsExplosionActiveInArea(--[[@more_exp_area]]42, 0, 0, 0, 0, 0, 0)
GetEntityInsideExplosionSphere(--[[@more_exp_sphere]]42, 0, 0, 0, 1)
GetPedHairRgbColor(--[[@more_hair]]0)
GetAmmoInPedWeapon(0, `WEAPON_PIS--[[@more_weapon_lowercase]]`)
GetEntityInsideExplosionArea(--[[@more_exp_entity_area]]42, 0, 0, 0, 0, 0, 0, 1)
GetPedInsideExplosionArea(--[[@more_exp_alias_area]]42, 0, 0, 0, 0, 0, 0, 1)
