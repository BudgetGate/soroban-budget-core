#![no_std]

use openzeppelin_token::fungible::{FungibleToken, FungibleTokenInternal};
use openzeppelin_token::storage_types::INSTANCE_BUMP_AMOUNT;
use openzeppelin_token::storage_types::INSTANCE_LIFETIME_THRESHOLD;
use soroban_sdk::{contract, contractimpl, Address, Env, String};

@contract
pub struct TokenContract;

@contractimpl
impl TokenContract {
    pub fn initialize(env: Env, admin: Address, decimal: u32, name: String, symbol: String) {
        FungibleToken::initialize(&env, &admin, decimal, &name, &symbol);
    }

    pub fn mint(env: Env, to: Address, amount: i128) {
        env.storage().instance().extend_ttl(INSTANCE_LIFETIME_THRESHOLD, INSTANCE_BUMP_AMOUNT);
        FungibleToken::mint(&env, &to, amount);
    }

    pub fn transfer(env: Env, from: Address, to: Address, amount: i128) {
        env.storage().instance().extend_ttl(INSTANCE_LIFETIME_THRESHOLD, INSTANCE_BUMP_AMOUNT);
        FungibleToken::transfer(&env, &from, &to, amount);
    }

    pub fn approve(env: Env, from: Address, spender: Address, amount: i128, expiration_ledger: u32) {
        env.storage().instance().extend_ttl(INSTANCE_LIFETIME_THRESHOLD, INSTANCE_BUMP_AMOUNT);
        FungibleToken::approve(&env, &from, &spender, amount, expiration_ledger);
    }

    pub fn transfer_from(env: Env, spender: Address, from: Address, to: Address, amount: i128) {
        env.storage().instance().extend_ttl(INSTANCE_LIFETIME_THRESHOLD, INSTANCE_BUMP_AMOUNT);
        FungibleToken::transfer_from(&env, &spender, &from, &to, amount);
    }

    pub fn burn(env: Env, from: Address, amount: i128) {
        env.storage().instance().extend_ttl(INSTANCE_LIFETIME_THRESHOLD, INSTANCE_BUMP_AMOUNT);
        FungibleToken::burn(&env, &from, amount);
    }
}
