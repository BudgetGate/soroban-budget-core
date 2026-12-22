#![no_std]
//! v1: a plain SEP-41 token built from OpenZeppelin's `stellar-tokens` (MIT licence). The
//! standard functions come from the library; this file only adds the constructor and an
//! owner-only `mint`.
//!
//! This example is not affiliated with or endorsed by OpenZeppelin, and it is not audited.
use soroban_sdk::{contract, contractimpl, Address, Env, MuxedAddress, String};
use stellar_tokens::fungible::{burnable::FungibleBurnable, Base, FungibleToken};

#[contract]
pub struct Token;

#[contractimpl]
impl Token {
    pub fn __constructor(e: &Env, owner: Address) {
        Base::set_metadata(
            e,
            7,
            String::from_str(e, "Budget Example Token"),
            String::from_str(e, "BET"),
        );
        e.storage().instance().set(&soroban_sdk::symbol_short!("OWNER"), &owner);
    }

    pub fn mint(e: &Env, to: Address, amount: i128) {
        let owner: Address = e
            .storage()
            .instance()
            .get(&soroban_sdk::symbol_short!("OWNER"))
            .expect("owner is set by the constructor");
        owner.require_auth();
        Base::mint(e, &to, amount);
    }
}

#[contractimpl(contracttrait)]
impl FungibleToken for Token {
    type ContractType = Base;
}

#[contractimpl(contracttrait)]
impl FungibleBurnable for Token {}
